// Modified by Hygon Information Technology Co., Ltd., 2026.

/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * Copyright (C) 2026 Hygon Information Technology Co., Ltd.
 * See LICENSE for license information.
 */

package webhooks

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	admissionv1 "k8s.io/api/admission/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/validation/field"
	ctrlruntime "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/webhook"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/common/pkg/common"
	commonconfig "github.com/HYGON-AI-DAS/SAFE/common/pkg/config"
	"github.com/HYGON-AI-DAS/SAFE/utils/pkg/stringutil"
)

var (
	GpuResourceWhiteList = []string{common.HygonHcu}
)

const legacyRdmaCleanupAnnotation = "primus-safe.hygon.com/cleanup-legacy-rdma"

// AddNodeFlavorWebhook registers the node flavor validation and mutation webhooks.
func AddNodeFlavorWebhook(mgr ctrlruntime.Manager, server *webhook.Server, decoder admission.Decoder) {
	(*server).Register(generateMutatePath(v1.NodeFlavorKind), &webhook.Admission{Handler: &NodeFlavorMutator{
		Client:  mgr.GetClient(),
		decoder: decoder,
	}})
	(*server).Register(generateValidatePath(v1.NodeFlavorKind), &webhook.Admission{Handler: &NodeFlavorValidator{
		Client:  mgr.GetClient(),
		decoder: decoder,
	}})
}

// NodeFlavorMutator handles mutation logic for NodeFlavor resources.
type NodeFlavorMutator struct {
	client.Client
	decoder admission.Decoder
}

// Handle processes node flavor creation requests and applies normalizations.
func (m *NodeFlavorMutator) Handle(_ context.Context, req admission.Request) admission.Response {
	if req.Operation != admissionv1.Create {
		return admission.Allowed("")
	}
	nf := &v1.NodeFlavor{}
	if err := m.decoder.Decode(req, nf); err != nil {
		return handleError(v1.NodeFlavorKind, err)
	}
	m.mutateOnCreation(nf)
	data, err := json.Marshal(nf)
	if err != nil {
		return handleError(v1.NodeFlavorKind, err)
	}
	return admission.PatchResponseFromRaw(req.Object.Raw, data)
}

// mutateOnCreation applies default values and normalizations during creation.
func (m *NodeFlavorMutator) mutateOnCreation(nf *v1.NodeFlavor) {
	nf.Name = stringutil.NormalizeName(nf.Name)
	if nf.Spec.Gpu != nil && nf.Spec.Gpu.Quantity.IsZero() {
		nf.Spec.Gpu = nil
	}
}

// mutateExtendResources applies mutations to the resource.
func (m *NodeFlavorMutator) mutateExtendResources(nf *v1.NodeFlavor) {
	extendResources := make(corev1.ResourceList)
	for key, val := range nf.Spec.ExtendResources {
		strKey := string(key)
		strKey = strings.Trim(strKey, " ")
		if strKey == "" {
			continue
		}
		extendResources[corev1.ResourceName(strKey)] = val
	}
	nf.Spec.ExtendResources = extendResources
}

// NodeFlavorValidator validates NodeFlavor resources on create and update operations.
type NodeFlavorValidator struct {
	client.Client
	decoder admission.Decoder
}

// Handle validates node flavor resources on create, update, and delete operations.
func (v *NodeFlavorValidator) Handle(_ context.Context, req admission.Request) admission.Response {
	newFlavor := &v1.NodeFlavor{}
	var err error
	if err = v.decoder.Decode(req, newFlavor); err != nil {
		return handleError(v1.NodeFlavorKind, err)
	}
	if !newFlavor.GetDeletionTimestamp().IsZero() {
		return admission.Allowed("")
	}

	switch req.Operation {
	case admissionv1.Create:
		err = v.validateCommon(newFlavor)
		if err == nil {
			err = validateNodeFlavorRdmaRatcheting(nil, newFlavor)
		}
	case admissionv1.Update:
		err = v.validateCommon(newFlavor)
		if err == nil {
			oldFlavor := &v1.NodeFlavor{}
			if decodeErr := v.decoder.DecodeRaw(req.OldObject, oldFlavor); decodeErr != nil {
				err = decodeErr
			} else {
				err = validateNodeFlavorRdmaRatcheting(oldFlavor, newFlavor)
			}
		}
	default:
	}
	if err != nil {
		return handleError(v1.NodeFlavorKind, err)
	}
	return admission.Allowed("")
}

// validateCommon validates CPU, memory, GPU and disk specifications.
func (v *NodeFlavorValidator) validateCommon(nf *v1.NodeFlavor) error {
	if nf.Spec.Cpu.Quantity.Value() <= 0 {
		return fmt.Errorf("invalid cpu: %s", nf.Spec.Cpu.Quantity.String())
	}
	if nf.Spec.Memory.Value() <= 0 {
		return fmt.Errorf("invalid memory: %s", nf.Spec.Memory.String())
	}
	if nf.Spec.Gpu != nil {
		if !isValidGpuResource(nf.Spec.Gpu.ResourceName) {
			return fmt.Errorf("invalid gpu resourceName: %s", nf.Spec.Gpu.ResourceName)
		}
		if nf.Spec.Gpu.Quantity.Value() <= 0 {
			return fmt.Errorf("invalid gpu quantity: %s", nf.Spec.Gpu.Quantity.String())
		}
	}
	if nf.Spec.RootDisk != nil {
		if nf.Spec.RootDisk.Count <= 0 || nf.Spec.RootDisk.Quantity.Value() <= 0 {
			return fmt.Errorf("invalid root disk: %v", *nf.Spec.RootDisk)
		}
	}
	if nf.Spec.DataDisk != nil {
		if nf.Spec.DataDisk.Count <= 0 || nf.Spec.DataDisk.Quantity.Value() <= 0 {
			return fmt.Errorf("invalid root disk: %v", *nf.Spec.DataDisk)
		}
	}
	ephemeralStorage, ok := nf.Spec.ExtendResources[corev1.ResourceEphemeralStorage]
	if ok && ephemeralStorage.Value() <= 0 {
		return fmt.Errorf("invalid %s: %v", corev1.ResourceEphemeralStorage, ephemeralStorage.String())
	}
	return nil
}

// validateNodeFlavorRdmaRatcheting permits an unchanged legacy RDMA entry so
// old objects remain readable, while rejecting every new, removed or modified
// RDMA-prefixed NodeFlavor value. Runtime discovery never consumes these fields.
func validateNodeFlavorRdmaRatcheting(oldFlavor, newFlavor *v1.NodeFlavor) error {
	oldValues := make(corev1.ResourceList)
	if oldFlavor != nil {
		for name, value := range oldFlavor.Spec.ExtendResources {
			if commonconfig.IsRdmaResourceName(string(name)) {
				oldValues[name] = value
			}
		}
	}
	newValues := make(corev1.ResourceList)
	for name, value := range newFlavor.Spec.ExtendResources {
		if commonconfig.IsRdmaResourceName(string(name)) {
			newValues[name] = value
		}
	}
	cleanupRequested := oldFlavor != nil &&
		v1.GetAnnotation(newFlavor, legacyRdmaCleanupAnnotation) == v1.TrueStr
	if cleanupRequested {
		// The explicit cleanup marker is retained as audit metadata. Once all
		// legacy values are gone it must not make unrelated future edits fail,
		// and it still cannot authorize adding a new RDMA value.
		if len(oldValues) == 0 && len(newValues) == 0 {
			return nil
		}
		if len(newValues) >= len(oldValues) {
			return field.Forbidden(field.NewPath("metadata").Key("annotations").Key(legacyRdmaCleanupAnnotation),
				"cleanup must remove at least one legacy RDMA NodeFlavor value")
		}
		for name, newValue := range newValues {
			oldValue, existed := oldValues[name]
			if !existed || oldValue.Cmp(newValue) != 0 {
				return field.Forbidden(field.NewPath("spec").Key("extendedResources").Key(string(name)),
					"cleanup may only remove existing legacy RDMA values")
			}
		}
		return nil
	}
	if len(oldValues) != len(newValues) {
		return field.Forbidden(field.NewPath("spec").Key("extendedResources"),
			"RDMA resources are discovered from live Nodes and cannot be edited in NodeFlavor")
	}
	for name, oldValue := range oldValues {
		newValue, ok := newValues[name]
		if !ok || oldValue.Cmp(newValue) != 0 {
			return field.Forbidden(field.NewPath("spec").Key("extendedResources").Key(string(name)),
				"legacy RDMA NodeFlavor values are inert and immutable")
		}
	}
	return nil
}

// validateImmutableFields ensures GPU and resource specifications cannot be modified.
func (v *NodeFlavorValidator) validateImmutableFields(oldFlavor, newFlavor *v1.NodeFlavor) error {
	if (newFlavor.Spec.Gpu == nil && oldFlavor.Spec.Gpu != nil) ||
		(newFlavor.Spec.Gpu != nil && oldFlavor.Spec.Gpu == nil) {
		return field.Forbidden(field.NewPath("spec").Key("gpu"), "immutable")
	}
	if newFlavor.Spec.Gpu != nil && oldFlavor.Spec.Gpu != nil {
		if newFlavor.Spec.Gpu.ResourceName != oldFlavor.Spec.Gpu.ResourceName {
			return field.Forbidden(field.NewPath("spec").Key("gpu").Key("resourceName"), "immutable")
		}
		if newFlavor.Spec.Gpu.Quantity.Value() != oldFlavor.Spec.Gpu.Quantity.Value() {
			return field.Forbidden(field.NewPath("spec").Key("gpu").Key("quantity"), "immutable")
		}
		if newFlavor.Spec.Gpu.Product != oldFlavor.Spec.Gpu.Product {
			return field.Forbidden(field.NewPath("spec").Key("gpu").Key("product"), "immutable")
		}
	}
	return nil
}

func isValidGpuResource(name string) bool {
	for _, n := range GpuResourceWhiteList {
		if name == n {
			return true
		}
	}
	return false
}

// getNodeFlavor retrieves the requested information.
func getNodeFlavor(ctx context.Context, cli client.Client, flavorId string) (*v1.NodeFlavor, error) {
	if flavorId == "" {
		return nil, nil
	}
	nf := &v1.NodeFlavor{}
	if err := cli.Get(ctx, client.ObjectKey{Name: flavorId}, nf); err != nil {
		return nil, err
	}
	return nf, nil
}
