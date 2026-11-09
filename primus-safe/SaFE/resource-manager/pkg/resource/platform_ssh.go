package resource

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"reflect"
	"strconv"

	"golang.org/x/crypto/ssh"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/common/pkg/common"
	"github.com/HYGON-AI-DAS/SAFE/resource-manager/pkg/utils"
)

const platformSSHAnnotation = "primus-safe/ssh-proxy-authorization"

func automaticSSHSetupEnabled() bool {
	enabled, _ := strconv.ParseBool(os.Getenv("PRIMUS_SAFE_AUTO_AUTHORIZE_SSH"))
	return enabled
}

func platformSSHSecretKey() types.NamespacedName {
	namespace := os.Getenv("PRIMUS_SAFE_SSH_PROXY_SECRET_NAMESPACE")
	if namespace == "" {
		namespace = common.PrimusSafeNamespace
	}
	name := os.Getenv("PRIMUS_SAFE_SSH_PROXY_SECRET")
	if name == "" {
		name = "primus-safe-ssh-proxy"
	}
	return types.NamespacedName{Namespace: namespace, Name: name}
}

func readPlatformSSHSecret(ctx context.Context, cli client.Client) (*corev1.Secret, error) {
	secret := &corev1.Secret{}
	if err := cli.Get(ctx, platformSSHSecretKey(), secret); err != nil {
		return nil, fmt.Errorf("read platform SSH Secret: %w", err)
	}
	signer, err := ssh.ParsePrivateKey(secret.Data["id_rsa"])
	if err != nil {
		return nil, fmt.Errorf("platform SSH Secret has an invalid private key")
	}
	public, _, _, rest, err := ssh.ParseAuthorizedKey(secret.Data["id_rsa.pub"])
	if err != nil || len(bytes.TrimSpace(rest)) != 0 || !bytes.Equal(signer.PublicKey().Marshal(), public.Marshal()) {
		return nil, fmt.Errorf("platform SSH Secret must contain one matching id_rsa/id_rsa.pub pair")
	}
	return secret, nil
}

func (r *WorkspaceReconciler) syncPlatformSSHSecret(ctx context.Context, namespace string, target kubernetes.Interface) error {
	if !automaticSSHSetupEnabled() {
		return nil
	}
	source, err := readPlatformSSHSecret(ctx, r.Client)
	if err != nil {
		return err
	}
	desired := map[string][]byte{"id_rsa": append([]byte(nil), source.Data["id_rsa"]...), "id_rsa.pub": append([]byte(nil), source.Data["id_rsa.pub"]...)}
	return retry.OnError(retry.DefaultRetry, func(err error) bool { return apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err) }, func() error {
		current, err := target.CoreV1().Secrets(namespace).Get(ctx, source.Name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			_, err = target.CoreV1().Secrets(namespace).Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: source.Name, Namespace: namespace}, Type: corev1.SecretTypeOpaque, Data: desired}, metav1.CreateOptions{})
			return err
		}
		if err != nil {
			return err
		}
		if reflect.DeepEqual(current.Data, desired) && current.Type == corev1.SecretTypeOpaque {
			return nil
		}
		current.Data = desired
		current.Type = corev1.SecretTypeOpaque
		_, err = target.CoreV1().Secrets(namespace).Update(ctx, current, metav1.UpdateOptions{})
		return err
	})
}

func (r *WorkspaceReconciler) platformSSHSecretEvents() handler.EventHandler {
	return handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []ctrl.Request {
		if !automaticSSHSetupEnabled() || client.ObjectKeyFromObject(obj) != platformSSHSecretKey() {
			return nil
		}
		list := &v1.WorkspaceList{}
		if err := r.List(ctx, list); err != nil {
			return nil
		}
		requests := make([]ctrl.Request, 0, len(list.Items))
		for _, workspace := range list.Items {
			requests = append(requests, ctrl.Request{NamespacedName: types.NamespacedName{Name: workspace.Name}})
		}
		return requests
	})
}

func (r *NodeReconciler) platformSSHSecretEvents() handler.EventHandler {
	return handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []ctrl.Request {
		if !automaticSSHSetupEnabled() {
			return nil
		}
		key := client.ObjectKeyFromObject(obj)
		list := &v1.NodeList{}
		if err := r.List(ctx, list); err != nil {
			return nil
		}
		var requests []ctrl.Request
		for _, node := range list.Items {
			ref := node.Spec.SSHSecret
			if key == platformSSHSecretKey() || (ref != nil && ref.Name == key.Name && ref.Namespace == key.Namespace) {
				requests = append(requests, ctrl.Request{NamespacedName: types.NamespacedName{Name: node.Name}})
			}
		}
		return requests
	})
}

// Only explicit Node login credentials authorize this opt-in operation. Imported
// inventory nodes without credentials retain their SSH-free reconciliation path.
func (r *NodeReconciler) ensurePlatformSSHAuthorization(ctx context.Context, node *v1.Node) error {
	if !automaticSSHSetupEnabled() || node.Spec.SSHSecret == nil || node.GetSpecCluster() == "" {
		return nil
	}
	source, err := readPlatformSSHSecret(ctx, r.Client)
	if err != nil {
		return err
	}
	login := &corev1.Secret{}
	if err := r.Get(ctx, types.NamespacedName{Name: node.Spec.SSHSecret.Name, Namespace: node.Spec.SSHSecret.Namespace}, login); err != nil {
		return err
	}
	port := 0
	if node.Spec.Port != nil {
		port = int(*node.Spec.Port)
	}
	signature := fmt.Sprintf("%x", sha256.Sum256([]byte(string(source.Data["id_rsa.pub"])+"\x00"+string(login.Data[utils.Username])+"\x00"+node.Spec.PrivateIP+"\x00"+strconv.Itoa(port)+"\x00"+node.Spec.SSHSecret.Name+"\x00"+node.Spec.SSHSecret.Namespace)))
	if node.Annotations[platformSSHAnnotation] == signature {
		return nil
	}
	connection, err := utils.GetSSHClient(ctx, r.Client, node)
	if err != nil {
		return fmt.Errorf("platform SSH initialization needs valid Node login credentials: %w", err)
	}
	defer connection.Close()
	if err := appendAuthorizedPublicKey(connection, source.Data["id_rsa.pub"]); err != nil {
		return err
	}
	before := node.DeepCopy()
	if node.Annotations == nil {
		node.Annotations = map[string]string{}
	}
	node.Annotations[platformSSHAnnotation] = signature
	return r.Patch(ctx, node, client.MergeFrom(before))
}

// Resolve the actual SSH account's home via NSS; do not assume /home/<user>.
// Only the public key crosses this SSH session. Existing authorizations survive.
func appendAuthorizedPublicKey(connection *ssh.Client, public []byte) error {
	script, err := authorizedPublicKeyScript(public, "")
	if err != nil {
		return err
	}
	session, err := connection.NewSession()
	if err != nil {
		return err
	}
	defer session.Close()
	if err := session.Run(script); err != nil {
		return fmt.Errorf("install platform SSH public key in login account: %w", err)
	}
	return nil
}

func authorizedPublicKeyScript(public []byte, username string) (string, error) {
	key, _, _, rest, err := ssh.ParseAuthorizedKey(public)
	if err != nil || len(bytes.TrimSpace(rest)) != 0 {
		return "", fmt.Errorf("invalid SSH public key")
	}
	encoded := base64.StdEncoding.EncodeToString(ssh.MarshalAuthorizedKey(key))
	script := `set -eu
umask 077
account=$(printf '%s' '` + base64.StdEncoding.EncodeToString([]byte(username)) + `' | base64 -d)
if [ -z "$account" ]; then account=$(id -u); fi
entry=$(getent passwd "$account")
home=$(printf '%s\n' "$entry" | cut -d: -f6)
uid=$(printf '%s\n' "$entry" | cut -d: -f3)
gid=$(printf '%s\n' "$entry" | cut -d: -f4)
test -n "$home" && test -d "$home"
mkdir -p "$home/.ssh"
chmod 700 "$home/.ssh"
if command -v flock >/dev/null 2>&1; then
 touch "$home/.ssh/.primus-safe-authorize.lock"
 if [ "$(id -u)" = 0 ]; then chown "$uid:$gid" "$home/.ssh/.primus-safe-authorize.lock"; fi
 exec 9>"$home/.ssh/.primus-safe-authorize.lock"; flock -x 9
fi
auth="$home/.ssh/authorized_keys"
touch "$auth"
key=$(printf '%s' '` + encoded + `' | base64 -d)
kind=$(printf '%s\n' "$key" | awk '{print $1}')
body=$(printf '%s\n' "$key" | awk '{print $2}')
if ! awk -v kind="$kind" -v body="$body" '$1==kind && $2==body {found=1} END {exit !found}' "$auth"; then
 printf '\n%s\n' "$key" >> "$auth"
fi
chmod 600 "$auth"
if [ "$(id -u)" = 0 ]; then chown "$uid:$gid" "$home/.ssh" "$auth"; fi
`
	return script, nil
}
