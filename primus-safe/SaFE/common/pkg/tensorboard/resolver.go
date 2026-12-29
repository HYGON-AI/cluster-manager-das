/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

// Package tensorboard contains the validation and storage-resolution rules
// shared by the API and the TensorBoard controller.
package tensorboard

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"sort"
	"strings"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
)

const (
	PyTorchJobKind = "PyTorchJob"
	UserDirPrefix  = "users"
)

// ResolvedConfig is the immutable input used to create a TensorBoardSession.
type ResolvedConfig struct {
	Image            string
	LogDir           string
	Storage          v1.TensorBoardStorageSpec
	ImagePullSecrets []string
}

func normalizeAbsoluteUnixPath(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("tensorBoard.logDir is required")
	}
	if strings.ContainsRune(value, '\x00') || !strings.HasPrefix(value, "/") {
		return "", fmt.Errorf("tensorBoard.logDir must be an absolute Unix path")
	}
	clean := path.Clean(value)
	if clean == "/" || clean == "." || clean == ".." {
		return "", fmt.Errorf("tensorBoard.logDir must name a directory below a workspace mount")
	}
	return clean, nil
}

func containsPath(parent, child string) bool {
	if parent == "/" {
		return true
	}
	return child == parent || strings.HasPrefix(child, parent+"/")
}

// Resolve validates a TensorBoard request and selects exactly one most-specific
// workspace volume. Workload-local mounts remain intentionally unsupported.
func Resolve(workload *v1.Workload, workspace *v1.Workspace) (*ResolvedConfig, error) {
	if workload == nil || workload.Spec.TensorBoard == nil || !workload.Spec.TensorBoard.Enabled {
		return nil, nil
	}
	if workspace == nil {
		return nil, fmt.Errorf("workspace is required for TensorBoard")
	}
	if workload.Spec.Kind != PyTorchJobKind {
		return nil, fmt.Errorf("TensorBoard is supported only for PyTorchJob training workloads")
	}
	if !v1.IsEnableWorkspaceStorage(workload) {
		return nil, fmt.Errorf("TensorBoard requires workspace storage")
	}
	logDir, err := normalizeAbsoluteUnixPath(workload.Spec.TensorBoard.LogDir)
	if err != nil {
		return nil, err
	}

	image := ""
	for _, candidate := range workload.Spec.Images {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		if image == "" {
			image = candidate
			continue
		}
		if candidate != image {
			return nil, fmt.Errorf("all training roles must use the same image when TensorBoard is enabled")
		}
	}
	if image == "" {
		return nil, fmt.Errorf("training image is required for TensorBoard")
	}

	type match struct {
		vol            v1.WorkspaceVolume
		mount, subPath string
	}
	matches := make([]match, 0, 1)
	userDir := path.Join(UserDirPrefix, v1.GetUserId(workload))
	for _, volume := range workspace.Spec.Volumes {
		mount := path.Clean(volume.MountPath)
		subPath := path.Clean(volume.SubPath)
		if subPath == "." {
			subPath = ""
		}
		if volume.EnableUserDir {
			mount = path.Join(mount, userDir)
			subPath = path.Join(subPath, userDir)
		}
		if containsPath(mount, logDir) {
			if volume.Type != v1.PFS && volume.Type != v1.HOSTPATH {
				return nil, fmt.Errorf("TensorBoard log directory is covered by unsupported %s volume %q", volume.Type, volume.MountPath)
			}
			if volume.Type == v1.HOSTPATH {
				hostPath, hostPathErr := normalizeAbsoluteUnixPath(volume.HostPath)
				if hostPathErr != nil {
					return nil, fmt.Errorf("TensorBoard hostPath volume %q has invalid hostPath: %w", volume.MountPath, hostPathErr)
				}
				volume.HostPath = hostPath
			}
			matches = append(matches, match{vol: volume, mount: mount, subPath: subPath})
		}
	}
	if len(matches) == 0 {
		return nil, fmt.Errorf("TensorBoard log directory is not covered by a workspace volume")
	}
	sort.Slice(matches, func(i, j int) bool { return len(matches[i].mount) > len(matches[j].mount) })
	if len(matches) > 1 && len(matches[0].mount) == len(matches[1].mount) {
		return nil, fmt.Errorf("TensorBoard log directory is covered by multiple equally specific volumes")
	}
	selected := matches[0]
	fingerprintInput := fmt.Sprintf("%d\x00%s\x00%s\x00%s\x00%s\x00%s", selected.vol.Id, selected.vol.Type, selected.mount, selected.subPath, selected.vol.HostPath, selected.vol.StorageClass)
	fingerprint := sha256.Sum256([]byte(fingerprintInput))
	claimName := ""
	if selected.vol.Type == v1.PFS {
		claimName = selected.vol.GenFullVolumeId()
	}

	secretSet := map[string]struct{}{}
	for _, ref := range workspace.Spec.ImageSecrets {
		if ref.Name != "" {
			secretSet[ref.Name] = struct{}{}
		}
	}
	for _, secret := range workload.Spec.Secrets {
		if secret.Type == v1.SecretImage && secret.Id != "" {
			secretSet[secret.Id] = struct{}{}
		}
	}
	secrets := make([]string, 0, len(secretSet))
	for name := range secretSet {
		secrets = append(secrets, name)
	}
	sort.Strings(secrets)

	workload.Spec.TensorBoard.LogDir = logDir
	return &ResolvedConfig{
		Image:  image,
		LogDir: logDir,
		Storage: v1.TensorBoardStorageSpec{
			VolumeName: selected.vol.GenFullVolumeId(), Type: selected.vol.Type,
			ClaimName: claimName, HostPath: selected.vol.HostPath, MountPath: selected.mount,
			SubPath: selected.subPath, Fingerprint: hex.EncodeToString(fingerprint[:]),
		},
		ImagePullSecrets: secrets,
	}, nil
}

// SessionName derives a DNS-safe name from a mutable display id plus the
// immutable workload UID, preventing stale sessions from being adopted.
func SessionName(workloadID, workloadUID string) string {
	base := strings.ToLower(workloadID)
	var b strings.Builder
	for _, r := range base {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	base = strings.Trim(b.String(), "-")
	if base == "" {
		base = "workload"
	}
	digest := sha256.Sum256([]byte(workloadUID))
	suffix := hex.EncodeToString(digest[:6])
	maxBase := 63 - len("tb--") - len(suffix)
	if len(base) > maxBase {
		base = strings.TrimRight(base[:maxBase], "-")
	}
	return "tb-" + base + "-" + suffix
}
