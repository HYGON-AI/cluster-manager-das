package resources

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/apiserver/pkg/handlers/resources/view"
	"github.com/HYGON-AI-DAS/SAFE/common/pkg/common"
	commonconfig "github.com/HYGON-AI-DAS/SAFE/common/pkg/config"
	dbutils "github.com/HYGON-AI-DAS/SAFE/common/pkg/database/utils"
	commonerrors "github.com/HYGON-AI-DAS/SAFE/common/pkg/errors"
	commonutils "github.com/HYGON-AI-DAS/SAFE/common/pkg/utils"
)

const (
	viewerGrantTTL        = 30 * time.Second
	viewerSessionTTL      = 15 * time.Minute
	grantComponentLabel   = "primus-safe.tensorboard/grant"
	grantUserLabel        = "primus-safe.tensorboard/user-hash"
	grantSessionLabel     = "primus-safe.tensorboard/session-uid"
	tensorBoardRouteLabel = "primus-safe.tensorboard/route"
	tensorBoardOwnerLabel = "primus-safe.tensorboard/owner-hash"
)

type viewerClaims struct {
	UserID      string `json:"u"`
	SessionUID  string `json:"s"`
	WorkloadID  string `json:"w"`
	WorkloadUID string `json:"wu"`
	Expires     int64  `json:"e"`
}

func (h *Handler) CreateTensorBoardViewerGrant(c *gin.Context) {
	handle(c, h.createTensorBoardViewerGrant)
}

func hashText(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}
func cookieName(uid string) string { return "tbv_" + hashText(uid)[:16] }

func (h *Handler) sessionByUID(ctx context.Context, uid string) (*v1.TensorBoardSession, error) {
	list := &v1.TensorBoardSessionList{}
	if err := h.List(ctx, list, client.InNamespace(common.PrimusSafeNamespace)); err != nil {
		return nil, err
	}
	for i := range list.Items {
		if string(list.Items[i].UID) == uid {
			return list.Items[i].DeepCopy(), nil
		}
	}
	return nil, apierrors.NewNotFound(v1.Resource("tensorboardsessions"), uid)
}

func (h *Handler) sessionByRoute(ctx context.Context, route string) (*v1.TensorBoardSession, error) {
	list := &v1.TensorBoardSessionList{}
	if err := h.List(ctx, list, client.InNamespace(common.PrimusSafeNamespace), client.MatchingLabels{tensorBoardRouteLabel: route}); err != nil {
		return nil, err
	}
	want := "/sessions/" + route
	for i := range list.Items {
		if list.Items[i].Spec.PathPrefix == want {
			return list.Items[i].DeepCopy(), nil
		}
	}
	return nil, apierrors.NewNotFound(v1.Resource("tensorboardsessions"), route)
}

// tensorBoardViewerRunning is deliberately uncached. Every viewer request
// checks both the live Workload and, when enabled, the persisted DB record.
// Any unknown or terminal state fails closed.
func (h *Handler) tensorBoardViewerRunning(ctx context.Context, session *v1.TensorBoardSession) bool {
	if session == nil || session.Spec.DeleteNow || !session.DeletionTimestamp.IsZero() || session.Status.Phase != v1.TensorBoardSessionReady {
		return false
	}
	workload, err := h.getAdminWorkload(ctx, session.Spec.WorkloadID)
	if err != nil || string(workload.UID) != session.Spec.WorkloadUID || tensorBoardWorkloadEnded(workload) || workload.Status.Phase != v1.WorkloadRunning {
		return false
	}
	if commonconfig.IsDBEnable() {
		record, dbErr := h.dbClient.GetWorkload(ctx, session.Spec.WorkloadID)
		if dbErr != nil || (dbutils.ParseNullString(record.WorkloadUId) != "" && dbutils.ParseNullString(record.WorkloadUId) != session.Spec.WorkloadUID) {
			return false
		}
		phase := v1.WorkloadPhase(dbutils.ParseNullString(record.Phase))
		if phase == v1.WorkloadSucceeded || phase == v1.WorkloadFailed || phase == v1.WorkloadStopped || !dbutils.ParseNullTime(record.EndTime).IsZero() {
			return false
		}
	}
	return true
}

func (h *Handler) createTensorBoardViewerGrant(c *gin.Context) (interface{}, error) {
	c.Header("Cache-Control", "no-store")
	if !viewerConfigured() {
		return nil, apierrors.NewServiceUnavailable("TensorBoard viewer is not configured")
	}
	ctx, name := c.Request.Context(), c.Param(common.Name)
	_, err := h.getAndSetUsername(c)
	if err != nil {
		return nil, err
	}
	workload, err := h.tensorBoardWorkload(ctx, name)
	if err != nil {
		return nil, err
	}
	session, err := h.tensorBoardSession(ctx, name, string(workload.UID))
	if err != nil {
		return nil, err
	}
	if session == nil || !h.tensorBoardViewerRunning(ctx, session) {
		return nil, commonerrors.NewConflict("TensorBoard is not ready")
	}

	userID := c.GetString(common.UserId)
	userHash := hashText(userID)[:32]
	random := make([]byte, 32)
	if _, err = rand.Read(random); err != nil {
		return nil, err
	}
	code := base64.RawURLEncoding.EncodeToString(random)
	expires := time.Now().UTC().Add(viewerGrantTTL)
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "tbgrant-" + hashText(code)[:32], Namespace: common.PrimusSafeNamespace, Labels: map[string]string{grantComponentLabel: "true", grantUserLabel: userHash, grantSessionLabel: string(session.UID)}}, StringData: map[string]string{
		"user-id": userID, "session-name": session.Name, "session-uid": string(session.UID), "workload-id": session.Spec.WorkloadID, "workload-uid": session.Spec.WorkloadUID, "expires-at": expires.Format(time.RFC3339Nano),
	}}
	if err = h.Create(ctx, secret); err != nil {
		return nil, err
	}
	bootstrap := commonconfig.GetTensorBoardViewerOrigin() + "/__safe/bootstrap#grant=" + url.QueryEscape(code)
	return &view.TensorBoardViewerGrantResponse{BootstrapURL: bootstrap}, nil
}

func viewerConfigured() bool {
	safeOrigin, viewerOrigin := commonconfig.GetTensorBoardSafeOrigin(), commonconfig.GetTensorBoardViewerOrigin()
	if !commonconfig.IsTensorBoardEnabled() || safeOrigin == "" || viewerOrigin == "" || safeOrigin == viewerOrigin {
		return false
	}
	return len(commonconfig.GetTensorBoardSigningKey()) >= 32
}

func setViewerHeaders(header http.Header) {
	header.Set("Content-Security-Policy", "sandbox allow-scripts allow-downloads allow-same-origin; default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data: blob:; worker-src 'self' blob:; child-src 'self' blob:; connect-src 'self'; form-action 'none'; base-uri 'none'; frame-ancestors "+commonconfig.GetTensorBoardSafeOrigin())
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Referrer-Policy", "no-referrer")
	header.Set("Cache-Control", "no-store")
	for _, name := range []string{"Clear-Site-Data", "Refresh", "Access-Control-Allow-Origin", "Access-Control-Allow-Credentials", "X-Frame-Options"} {
		header.Del(name)
	}
}

func (h *Handler) TensorBoardViewerBootstrap(c *gin.Context) {
	if !viewerConfigured() {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}
	header := c.Writer.Header()
	header.Set("Content-Type", "text/html; charset=utf-8")
	header.Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; connect-src 'self'; frame-ancestors "+commonconfig.GetTensorBoardSafeOrigin()+"; base-uri 'none'; form-action 'none'")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Referrer-Policy", "no-referrer")
	header.Set("Cache-Control", "no-store")
	c.String(http.StatusOK, `<!doctype html><meta charset="utf-8"><title>TensorBoard</title><script>
(async()=>{const g=new URLSearchParams(location.hash.slice(1)).get('grant');history.replaceState(null,'','/__safe/bootstrap');if(!g)throw Error('missing grant');const r=await fetch('/__safe/exchange',{method:'POST',headers:{'content-type':'application/json'},body:JSON.stringify({grant:g}),credentials:'same-origin'});if(!r.ok)throw Error('grant exchange failed');const x=await r.json();location.replace(x.path)})().catch(e=>{document.body.textContent='TensorBoard authorization failed: '+e.message})
</script>`)
}

func signClaims(claims viewerClaims) (string, error) {
	body, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(body)
	mac := hmac.New(sha256.New, []byte(commonconfig.GetTensorBoardSigningKey()))
	_, _ = mac.Write([]byte(encoded))
	return encoded + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func verifyClaims(value string) (*viewerClaims, error) {
	parts := strings.Split(value, ".")
	if len(parts) != 2 {
		return nil, fmt.Errorf("invalid viewer session")
	}
	mac := hmac.New(sha256.New, []byte(commonconfig.GetTensorBoardSigningKey()))
	_, _ = mac.Write([]byte(parts[0]))
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || !hmac.Equal(sig, mac.Sum(nil)) {
		return nil, fmt.Errorf("invalid viewer signature")
	}
	body, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, err
	}
	claims := &viewerClaims{}
	if err = json.Unmarshal(body, claims); err != nil {
		return nil, err
	}
	if time.Now().Unix() >= claims.Expires {
		return nil, fmt.Errorf("viewer session expired")
	}
	return claims, nil
}

func (h *Handler) TensorBoardViewerExchange(c *gin.Context) {
	if !viewerConfigured() {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}
	var req struct {
		Grant string `json:"grant"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	decodedGrant, err := base64.RawURLEncoding.DecodeString(req.Grant)
	if err != nil || len(decodedGrant) != 32 {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	name := "tbgrant-" + hashText(req.Grant)[:32]
	secret, err := h.clientSet.CoreV1().Secrets(common.PrimusSafeNamespace).Get(c.Request.Context(), name, metav1.GetOptions{})
	if err != nil {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}
	expires, err := time.Parse(time.RFC3339Nano, string(secret.Data["expires-at"]))
	if err != nil || time.Now().After(expires) {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}
	uid, rv := secret.UID, secret.ResourceVersion
	if err = h.clientSet.CoreV1().Secrets(common.PrimusSafeNamespace).Delete(c.Request.Context(), name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &rv}}); err != nil {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}
	sessionUID := string(secret.Data["session-uid"])
	session, err := h.sessionByUID(c.Request.Context(), sessionUID)
	if err != nil || session.Name != string(secret.Data["session-name"]) || !h.tensorBoardViewerRunning(c.Request.Context(), session) {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}
	claims := viewerClaims{UserID: string(secret.Data["user-id"]), SessionUID: sessionUID, WorkloadID: string(secret.Data["workload-id"]), WorkloadUID: string(secret.Data["workload-uid"]), Expires: time.Now().Add(viewerSessionTTL).Unix()}
	token, err := signClaims(claims)
	if err != nil {
		c.AbortWithStatus(http.StatusInternalServerError)
		return
	}
	viewerURL, _ := url.Parse(commonconfig.GetTensorBoardViewerOrigin())
	sameSite := http.SameSiteLaxMode
	secure := viewerURL.Scheme == "https"
	if secure {
		sameSite = http.SameSiteNoneMode
	}
	route := strings.TrimPrefix(session.Spec.PathPrefix, "/sessions/")
	http.SetCookie(c.Writer, &http.Cookie{Name: cookieName(route), Value: token, Path: session.Spec.PathPrefix + "/", MaxAge: int(viewerSessionTTL.Seconds()), HttpOnly: true, Secure: secure, SameSite: sameSite})
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"path": session.Spec.PathPrefix + "/"})
}

func canonicalViewerPath(raw, route string) bool {
	lower := strings.ToLower(raw)
	if strings.Contains(lower, "%2f") || strings.Contains(lower, "%5c") || strings.ContainsRune(raw, '\x00') || strings.Contains(raw, "\\") {
		return false
	}
	want := "/sessions/" + route
	if raw != want && !strings.HasPrefix(raw, want+"/") {
		return false
	}
	return path.Clean(raw) == strings.TrimSuffix(raw, "/") || path.Clean(raw)+"/" == raw
}

func tensorBoardServiceTarget(service *corev1.Service, session *v1.TensorBoardSession) (*url.URL, error) {
	if service == nil || session == nil {
		return nil, fmt.Errorf("TensorBoard service is unavailable")
	}
	if session.Status.ServiceUID == "" || string(service.UID) != session.Status.ServiceUID || service.Labels["primus-safe.tensorboard/session-uid"] != string(session.UID) {
		return nil, fmt.Errorf("TensorBoard service identity does not match session")
	}
	if service.Spec.ClusterIP == "" || service.Spec.ClusterIP == corev1.ClusterIPNone {
		return nil, fmt.Errorf("TensorBoard service has no routable cluster IP")
	}
	var servicePort int32
	for i := range service.Spec.Ports {
		if service.Spec.Ports[i].Name == "http" || service.Spec.Ports[i].Port == 6006 {
			servicePort = service.Spec.Ports[i].Port
			break
		}
	}
	if servicePort <= 0 {
		return nil, fmt.Errorf("TensorBoard service has no HTTP port")
	}
	return &url.URL{Scheme: "http", Host: net.JoinHostPort(service.Spec.ClusterIP, strconv.Itoa(int(servicePort)))}, nil
}

func (h *Handler) TensorBoardViewerProxy(c *gin.Context) {
	if !viewerConfigured() {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}
	if !allowedTensorBoardProxyMethod(c.Request.Method) {
		c.AbortWithStatus(http.StatusMethodNotAllowed)
		return
	}
	route := c.Param("route")
	if !canonicalViewerPath(c.Request.URL.EscapedPath(), route) {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	cookie, err := c.Request.Cookie(cookieName(route))
	if err != nil {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}
	claims, err := verifyClaims(cookie.Value)
	if err != nil {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}
	session, err := h.sessionByRoute(c.Request.Context(), route)
	if err != nil || string(session.UID) != claims.SessionUID || session.Spec.WorkloadID != claims.WorkloadID || session.Spec.WorkloadUID != claims.WorkloadUID || !h.tensorBoardViewerRunning(c.Request.Context(), session) {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}
	c.Set(common.UserId, claims.UserID)
	_, err = h.getAndSetUsername(c)
	if err != nil {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	factory, err := commonutils.GetK8sClientFactory(h.clientManager, session.Spec.ClusterID)
	if err != nil {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}
	service, err := factory.ClientSet().CoreV1().Services(session.Spec.Workspace).Get(c.Request.Context(), session.Name, metav1.GetOptions{})
	if err != nil {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}
	target, err := tensorBoardServiceTarget(service, session)
	if err != nil {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}
	originalPath := c.Request.URL.Path
	transport := http.DefaultTransport.(*http.Transport).Clone()
	proxy := &httputil.ReverseProxy{Transport: transport, Director: func(req *http.Request) {
		req.URL.Scheme, req.URL.Host = target.Scheme, target.Host
		req.URL.Path = originalPath
		req.URL.RawPath = ""
		req.Host = target.Host
		req.Header.Del("Authorization")
		req.Header.Del("Proxy-Authorization")
		req.Header.Del("Cookie")
		req.Header.Del("Origin")
		for _, name := range []string{"X-Auth-Request-User", "X-Auth-Request-Email", "X-Remote-User", "X-Forwarded-User"} {
			req.Header.Del(name)
		}
	}, ModifyResponse: func(resp *http.Response) error {
		for _, name := range []string{"Set-Cookie", "Clear-Site-Data", "Refresh", "Content-Security-Policy", "Access-Control-Allow-Origin", "Access-Control-Allow-Credentials", "X-Frame-Options"} {
			resp.Header.Del(name)
		}
		if location := resp.Header.Get("Location"); location != "" {
			u, parseErr := url.Parse(location)
			if parseErr != nil || u.IsAbs() || (!strings.HasPrefix(u.Path, session.Spec.PathPrefix+"/") && u.Path != session.Spec.PathPrefix) {
				return fmt.Errorf("unsafe upstream redirect")
			}
		}
		setViewerHeaders(resp.Header)
		return nil
	}, ErrorHandler: func(w http.ResponseWriter, req *http.Request, proxyErr error) {
		klog.ErrorS(proxyErr, "TensorBoard viewer upstream request failed", "session", session.Name, "route", route, "path", req.URL.Path)
		http.Error(w, "TensorBoard unavailable", http.StatusBadGateway)
	}}
	setViewerHeaders(c.Writer.Header())
	proxy.ServeHTTP(c.Writer, c.Request)
}

func allowedTensorBoardProxyMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions || method == http.MethodPost
}

func InitTensorBoardViewerRoutes(e *gin.Engine, h *Handler) {
	e.GET("/__safe/bootstrap", h.TensorBoardViewerBootstrap)
	e.POST("/__safe/exchange", h.TensorBoardViewerExchange)
	e.Any("/sessions/:route/*path", h.TensorBoardViewerProxy)
}
