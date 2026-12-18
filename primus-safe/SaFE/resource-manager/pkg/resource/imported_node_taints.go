// SPDX-License-Identifier: Apache-2.0

/*
 * Copyright (C) 2026 Hygon Information Technology Co., Ltd.
 * See LICENSE for license information.
 */

package resource

import (
	"encoding/json"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/klog/v2"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	commonfaults "github.com/HYGON-AI-DAS/SAFE/common/pkg/faults"
)

// Update this annotation and spec.taints in the same Kubernetes Node update.
const importedFaultTaintsAnnotation = v1.PrimusSafePrefix + "imported-fault-taints"

func isImportedFaultTaint(t corev1.Taint) bool {
	return t.Effect == corev1.TaintEffectNoSchedule && strings.HasPrefix(t.Key, v1.PrimusSafePrefix)
}

// mergeImportedFaultTaints reconciles SaFE's desired taints without taking
// ownership of taints already present on the Kubernetes Node.
func mergeImportedFaultTaints(adminNode *v1.Node, k8sNode *corev1.Node) (bool, error) {
	desired := make(map[string]corev1.Taint)
	for _, taint := range adminNode.Spec.Taints {
		if isImportedFaultTaint(taint) {
			desired[taint.Key] = taint
		}
	}

	oldAnnotation := k8sNode.Annotations[importedFaultTaintsAnnotation]
	var previouslyOwned []corev1.Taint
	if oldAnnotation != "" {
		if err := json.Unmarshal([]byte(oldAnnotation), &previouslyOwned); err != nil {
			return false, fmt.Errorf("read imported fault taint ownership on %s: %w", k8sNode.Name, err)
		}
	}
	ownedValues := make(map[string]string, len(previouslyOwned))
	for _, taint := range previouslyOwned {
		if isImportedFaultTaint(taint) {
			ownedValues[taint.Key] = taint.Value
		}
	}

	var owned []corev1.Taint
	merged := make([]corev1.Taint, 0, len(k8sNode.Spec.Taints)+len(desired))
	for _, current := range k8sNode.Spec.Taints {
		if !isImportedFaultTaint(current) {
			merged = append(merged, current)
			continue
		}

		wanted, keep := desired[current.Key]
		delete(desired, current.Key)
		oldValue, wasOwned := ownedValues[current.Key]
		if !wasOwned || oldValue != current.Value {
			merged = append(merged, current)
			if keep && current.Value != wanted.Value {
				klog.Warningf("Imported node %s has a conflicting external taint %s", k8sNode.Name, current.Key)
			}
			continue
		}

		if keep {
			if current.Value != wanted.Value {
				current = wanted
			}
			merged = append(merged, current)
			owned = append(owned, corev1.Taint{Key: current.Key, Value: current.Value, Effect: current.Effect})
		}
	}
	for _, taint := range adminNode.Spec.Taints {
		if pending, ok := desired[taint.Key]; ok {
			merged = append(merged, pending)
			owned = append(owned, corev1.Taint{Key: pending.Key, Value: pending.Value, Effect: pending.Effect})
			delete(desired, taint.Key)
		}
	}

	annotation := ""
	if len(owned) > 0 {
		data, err := json.Marshal(owned)
		if err != nil {
			return false, err
		}
		annotation = string(data)
	}
	if annotation == oldAnnotation && commonfaults.IsTaintsEqualIgnoreOrder(merged, k8sNode.Spec.Taints) {
		return false, nil
	}
	k8sNode.Spec.Taints = merged
	if annotation == "" {
		delete(k8sNode.Annotations, importedFaultTaintsAnnotation)
	} else {
		v1.SetAnnotation(k8sNode, importedFaultTaintsAnnotation, annotation)
	}
	return true, nil
}
