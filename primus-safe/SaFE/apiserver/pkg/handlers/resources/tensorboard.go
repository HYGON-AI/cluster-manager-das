package resources

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/gin-gonic/gin"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	apitypes "k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/apiserver/pkg/handlers/resources/view"
	apiutils "github.com/HYGON-AI-DAS/SAFE/apiserver/pkg/utils"
	"github.com/HYGON-AI-DAS/SAFE/common/pkg/common"
	commonconfig "github.com/HYGON-AI-DAS/SAFE/common/pkg/config"
	dbutils "github.com/HYGON-AI-DAS/SAFE/common/pkg/database/utils"
	commonerrors "github.com/HYGON-AI-DAS/SAFE/common/pkg/errors"
	commontensorboard "github.com/HYGON-AI-DAS/SAFE/common/pkg/tensorboard"
	"github.com/HYGON-AI-DAS/SAFE/utils/pkg/backoff"
)

func (h *Handler) GetTensorBoard(c *gin.Context)    { handle(c, h.getTensorBoard) }
func (h *Handler) PutTensorBoard(c *gin.Context)    { handle(c, h.putTensorBoard) }
func (h *Handler) DeleteTensorBoard(c *gin.Context) { handle(c, h.deleteTensorBoard) }

func newTensorBoardPathPrefix() (string, error) {
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return "", fmt.Errorf("cannot generate TensorBoard route: %w", err)
	}
	return "/sessions/" + hex.EncodeToString(random), nil
}

func (h *Handler) tensorBoardSession(ctx context.Context, workloadID, workloadUID string) (*v1.TensorBoardSession, error) {
	list := &v1.TensorBoardSessionList{}
	if err := h.List(ctx, list, client.InNamespace(common.PrimusSafeNamespace), client.MatchingLabels{v1.WorkloadIdLabel: workloadID}); err != nil {
		return nil, err
	}
	for i := range list.Items {
		if list.Items[i].Spec.WorkloadUID == workloadUID {
			return list.Items[i].DeepCopy(), nil
		}
	}
	return nil, nil
}

// tensorBoardWorkload reads the live object first and uses the database only
// for an already-finished/not-found workload. It never recreates a live object.
func (h *Handler) tensorBoardWorkload(ctx context.Context, name string) (*v1.Workload, error) {
	workload, err := h.getAdminWorkload(ctx, name)
	if err == nil {
		return workload, nil
	}
	if !apierrors.IsNotFound(err) || !commonconfig.IsDBEnable() {
		return nil, err
	}
	dbWorkload, err := h.dbClient.GetWorkload(ctx, name)
	if err != nil {
		return nil, err
	}
	workload = generateWorkloadForAuth(name, dbutils.ParseNullString(dbWorkload.UserId), dbWorkload.Workspace, dbWorkload.Cluster)
	workload.UID = apitypes.UID(dbutils.ParseNullString(dbWorkload.WorkloadUId))
	_ = json.Unmarshal([]byte(dbWorkload.GVK), &workload.Spec.GroupVersionKind)
	if str := dbutils.ParseNullString(dbWorkload.Images); str != "" {
		_ = json.Unmarshal([]byte(str), &workload.Spec.Images)
	}
	if len(workload.Spec.Images) == 0 && dbWorkload.Image != "" {
		workload.Spec.Images = []string{dbWorkload.Image}
	}
	v1.SetAnnotation(workload, v1.UseWorkspaceStorageAnnotation, fmt.Sprintf("%t", dbWorkload.UseWorkspaceStorage))
	if str := dbutils.ParseNullString(dbWorkload.TensorBoard); str != "" && str != "null" {
		_ = json.Unmarshal([]byte(str), &workload.Spec.TensorBoard)
	}
	if end := dbutils.ParseNullTime(dbWorkload.EndTime); !end.IsZero() {
		t := metav1.NewTime(end)
		workload.Status.EndTime = &t
	}
	workload.Status.Phase = v1.WorkloadPhase(dbutils.ParseNullString(dbWorkload.Phase))
	return workload, nil
}

func tensorBoardWorkloadEnded(workload *v1.Workload) bool {
	return workload == nil || workload.IsEnd() || workload.Status.EndTime != nil ||
		workload.Status.Phase == v1.WorkloadSucceeded || workload.Status.Phase == v1.WorkloadFailed || workload.Status.Phase == v1.WorkloadStopped
}

func (h *Handler) getTensorBoard(c *gin.Context) (interface{}, error) {
	c.Header("Cache-Control", "no-store")
	ctx, name := c.Request.Context(), c.Param(common.Name)
	if _, err := h.getAndSetUsername(c); err != nil {
		return nil, err
	}
	workload, err := h.tensorBoardWorkload(ctx, name)
	if err != nil {
		return nil, err
	}
	response := &view.TensorBoardStatusResponse{Phase: "Disabled"}
	if workload.Spec.TensorBoard != nil {
		response.Enabled, response.LogDir = workload.Spec.TensorBoard.Enabled, workload.Spec.TensorBoard.LogDir
	}
	response.CanUpdateTensorBoard = workload.Status.Phase == v1.WorkloadRunning && !tensorBoardWorkloadEnded(workload)
	session, err := h.tensorBoardSession(ctx, name, string(workload.UID))
	if err != nil {
		return nil, err
	}
	if tensorBoardWorkloadEnded(workload) {
		response.Phase, response.Message = string(v1.TensorBoardSessionStopped), "训练已经结束，TensorBoard 已停止"
		return response, nil
	}
	if session != nil {
		response.Phase, response.Message, response.ResourceVersion = string(session.Status.Phase), session.Status.Message, session.ResourceVersion
		if response.Phase == "" {
			response.Phase = string(v1.TensorBoardSessionStarting)
		}
		response.ViewerAvailable = session.Status.Phase == v1.TensorBoardSessionReady && !session.Spec.DeleteNow && session.DeletionTimestamp.IsZero()
		return response, nil
	}
	response.ResourceVersion = workload.ResourceVersion
	if response.Enabled {
		if workload.Status.Phase == v1.WorkloadRunning {
			response.Phase, response.Message = string(v1.TensorBoardSessionIdle), "TensorBoard 尚未启动；确认目录后点击刷新"
		} else {
			response.Phase, response.Message = string(v1.TensorBoardSessionWaitingForDispatch), "等待训练容器开始运行"
		}
	}
	return response, nil
}

// putTensorBoard is the only ensure/start/reconfigure operation. Merely
// opening the detail tab and polling GET never creates a Session.
func (h *Handler) putTensorBoard(c *gin.Context) (interface{}, error) {
	c.Header("Cache-Control", "no-store")
	req := &view.TensorBoardConfigRequest{}
	if _, err := apiutils.ParseRequestBody(c.Request, req); err != nil {
		return nil, err
	}
	if !req.Enabled {
		return nil, commonerrors.NewBadRequest("TensorBoard can only be stopped with the training task")
	}
	ctx, name := c.Request.Context(), c.Param(common.Name)
	if _, err := h.getAndSetUsername(c); err != nil {
		return nil, err
	}
	workload, err := h.getAdminWorkload(ctx, name)
	if err != nil {
		return nil, err
	}
	if tensorBoardWorkloadEnded(workload) || workload.Status.Phase != v1.WorkloadRunning {
		return nil, commonerrors.NewConflict("训练容器尚未运行或训练已经结束，不能启动 TensorBoard")
	}
	workload.Spec.TensorBoard = &v1.TensorBoardSpec{Enabled: true, LogDir: strings.TrimSpace(req.LogDir)}
	workspace := &v1.Workspace{}
	if err = h.Get(ctx, client.ObjectKey{Name: workload.Spec.Workspace}, workspace); err != nil {
		return nil, err
	}
	resolved, err := commontensorboard.Resolve(workload, workspace)
	if err != nil {
		return nil, commonerrors.NewBadRequest(err.Error())
	}
	session, err := h.tensorBoardSession(ctx, name, string(workload.UID))
	if err != nil {
		return nil, err
	}
	if err = backoff.ConflictRetry(func() error {
		current, getErr := h.getAdminWorkload(ctx, name)
		if getErr != nil {
			return getErr
		}
		if tensorBoardWorkloadEnded(current) || current.Status.Phase != v1.WorkloadRunning {
			return commonerrors.NewConflict("训练已经结束，不能启动 TensorBoard")
		}
		before := current.DeepCopy()
		current.Spec.TensorBoard = &v1.TensorBoardSpec{Enabled: true, LogDir: resolved.LogDir}
		return h.Patch(ctx, current, client.MergeFrom(before))
	}, defaultRetryCount, defaultRetryDelay); err != nil {
		return nil, err
	}

	workload, err = h.getAdminWorkload(ctx, name)
	if err != nil {
		return nil, err
	}
	if session == nil {
		if err = h.createTensorBoardSession(ctx, workload, resolved); err != nil {
			return nil, err
		}
	} else {
		if session.Spec.DeleteNow || !session.DeletionTimestamp.IsZero() {
			return nil, commonerrors.NewConflict("TensorBoard 正在停止，请稍后重试")
		}
		if err = backoff.ConflictRetry(func() error {
			current := &v1.TensorBoardSession{}
			if getErr := h.Get(ctx, client.ObjectKeyFromObject(session), current); getErr != nil {
				return getErr
			}
			if current.Spec.WorkloadUID != string(workload.UID) {
				return commonerrors.NewConflict("TensorBoard 会话属于另一个训练实例")
			}
			before := current.DeepCopy()
			current.Spec.Image, current.Spec.LogDir, current.Spec.Storage = resolved.Image, resolved.LogDir, resolved.Storage
			current.Spec.ImagePullSecrets = resolved.ImagePullSecrets
			return h.Patch(ctx, current, client.MergeFrom(before))
		}, defaultRetryCount, defaultRetryDelay); err != nil {
			return nil, err
		}
	}
	return h.getTensorBoard(c)
}

// This endpoint remains for old clients. The current detail page has no
// separate stop/delete control; training Stop/Delete owns the lifecycle.
func (h *Handler) deleteTensorBoard(c *gin.Context) (interface{}, error) {
	c.Header("Cache-Control", "no-store")
	ctx, name := c.Request.Context(), c.Param(common.Name)
	if _, err := h.getAndSetUsername(c); err != nil {
		return nil, err
	}
	workload, err := h.tensorBoardWorkload(ctx, name)
	if err != nil {
		return nil, err
	}
	if err = h.requestTensorBoardCleanup(ctx, name, string(workload.UID)); err != nil {
		return nil, err
	}
	return &view.TensorBoardStatusResponse{Enabled: workload.Spec.TensorBoard != nil && workload.Spec.TensorBoard.Enabled, Phase: string(v1.TensorBoardSessionRevoking), Message: "TensorBoard 正在停止"}, nil
}

func (h *Handler) requestTensorBoardCleanup(ctx context.Context, workloadID, workloadUID string) error {
	session, err := h.tensorBoardSession(ctx, workloadID, workloadUID)
	if err != nil || session == nil {
		return err
	}
	return backoff.ConflictRetry(func() error {
		current := &v1.TensorBoardSession{}
		if getErr := h.Get(ctx, client.ObjectKeyFromObject(session), current); getErr != nil {
			return client.IgnoreNotFound(getErr)
		}
		if current.Spec.WorkloadUID != workloadUID || current.Spec.DeleteNow {
			return nil
		}
		before := current.DeepCopy()
		current.Spec.DeleteNow = true
		return h.Patch(ctx, current, client.MergeFrom(before))
	}, defaultRetryCount, defaultRetryDelay)
}
