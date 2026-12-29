package resource

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	kfake "k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func platformTestKey(t *testing.T) map[string][]byte {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	return map[string][]byte{"id_rsa": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: encoded}), "id_rsa.pub": ssh.MarshalAuthorizedKey(key)}
}

func TestPlatformSSHWorkspaceSyncRotationAndRepair(t *testing.T) {
	t.Setenv("PRIMUS_SAFE_AUTO_AUTHORIZE_SSH", "true")
	ctx := context.Background()
	key := platformSSHSecretKey()
	source := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace, OwnerReferences: []metav1.OwnerReference{{Name: "old-owner", UID: types.UID("old")}}}, Data: platformTestKey(t)}
	source.Data["unrelated-secret"] = []byte("must not propagate")
	scheme := kruntime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	admin := fake.NewClientBuilder().WithScheme(scheme).WithObjects(source).Build()
	r := &WorkspaceReconciler{ClusterBaseReconciler: &ClusterBaseReconciler{Client: admin}}
	target := kfake.NewSimpleClientset()
	if err := r.syncPlatformSSHSecret(ctx, "new-workspace", target); err != nil {
		t.Fatal(err)
	}
	result, err := target.CoreV1().Secrets("new-workspace").Get(ctx, key.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Data) != 2 || len(result.OwnerReferences) != 0 || string(result.Data["id_rsa.pub"]) != string(source.Data["id_rsa.pub"]) {
		t.Fatal("workspace secret must contain only the current key pair with fresh metadata")
	}
	if err := r.syncPlatformSSHSecret(ctx, "new-workspace", target); err != nil {
		t.Fatal(err)
	}
	for _, action := range target.Actions() {
		if action.GetVerb() == "update" {
			t.Fatal("unchanged keys must not trigger updates")
		}
	}
	if err := admin.Get(ctx, client.ObjectKeyFromObject(source), source); err != nil {
		t.Fatal(err)
	}
	source.Data = platformTestKey(t)
	if err := admin.Update(ctx, source); err != nil {
		t.Fatal(err)
	}
	if err := r.syncPlatformSSHSecret(ctx, "new-workspace", target); err != nil {
		t.Fatal(err)
	}
	result, err = target.CoreV1().Secrets("new-workspace").Get(ctx, key.Name, metav1.GetOptions{})
	if err != nil || string(result.Data["id_rsa.pub"]) != string(source.Data["id_rsa.pub"]) {
		t.Fatal("rotated key was not synchronized")
	}
	if err := target.CoreV1().Secrets("new-workspace").Delete(ctx, key.Name, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := r.syncPlatformSSHSecret(ctx, "new-workspace", target); err != nil {
		t.Fatal(err)
	}
}

func TestPlatformSSHRejectsMismatchedKeys(t *testing.T) {
	scheme := kruntime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	key := platformSSHSecretKey()
	data := platformTestKey(t)
	data["id_rsa.pub"] = platformTestKey(t)["id_rsa.pub"]
	cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace}, Data: data}).Build()
	if _, err := readPlatformSSHSecret(context.Background(), cli); err == nil {
		t.Fatal("mismatched pair accepted")
	}
}

func TestPlatformSSHUsesNSSHomeAndPreservesExistingKeys(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("requires POSIX shell")
	}
	home := filepath.Join(t.TempDir(), "shared-home")
	bin := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	mock := fmt.Sprintf("#!/bin/sh\nprintf 'test:x:%d:%d:test:%s:/bin/sh\\n'\n", os.Getuid(), os.Getgid(), home)
	if err := os.WriteFile(filepath.Join(bin, "getent"), []byte(mock), 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(home, ".ssh", "authorized_keys")
	existing := "# previous authorization\nssh-ed25519 AAAAexisting existing-user\n"
	if err := os.WriteFile(file, []byte(existing), 0600); err != nil {
		t.Fatal(err)
	}
	public := platformTestKey(t)["id_rsa.pub"]
	script, err := authorizedPublicKeyScript(public, "")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		cmd := exec.Command("/bin/sh", "-c", script)
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("authorization script: %v: %s", err, out)
		}
	}
	content, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(content), existing) || strings.Count(string(content), strings.TrimSpace(string(public))) != 1 {
		t.Fatal("existing keys changed or new key duplicated")
	}
	stat, err := os.Stat(file)
	if err != nil || stat.Mode().Perm() != 0600 {
		t.Fatal("incorrect authorized_keys permissions")
	}
}
