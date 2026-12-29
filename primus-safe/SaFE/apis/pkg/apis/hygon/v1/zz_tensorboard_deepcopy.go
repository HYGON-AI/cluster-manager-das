// Code generated-compatible deepcopy implementations for TensorBoard types.
// This file is intentionally separate so it can be replaced by the repository
// code-generation task without touching hand-written API definitions.
package v1

import runtime "k8s.io/apimachinery/pkg/runtime"

func (in *TensorBoardSession) DeepCopyInto(out *TensorBoardSession) {
	*out = *in
	out.TypeMeta = in.TypeMeta
	in.ObjectMeta.DeepCopyInto(&out.ObjectMeta)
	in.Spec.DeepCopyInto(&out.Spec)
	in.Status.DeepCopyInto(&out.Status)
}

func (in *TensorBoardSession) DeepCopy() *TensorBoardSession {
	if in == nil {
		return nil
	}
	out := new(TensorBoardSession)
	in.DeepCopyInto(out)
	return out
}

func (in *TensorBoardSession) DeepCopyObject() runtime.Object {
	if c := in.DeepCopy(); c != nil {
		return c
	}
	return nil
}

func (in *TensorBoardSessionList) DeepCopyInto(out *TensorBoardSessionList) {
	*out = *in
	out.TypeMeta = in.TypeMeta
	in.ListMeta.DeepCopyInto(&out.ListMeta)
	if in.Items != nil {
		out.Items = make([]TensorBoardSession, len(in.Items))
		for i := range in.Items {
			in.Items[i].DeepCopyInto(&out.Items[i])
		}
	}
}

func (in *TensorBoardSessionList) DeepCopy() *TensorBoardSessionList {
	if in == nil {
		return nil
	}
	out := new(TensorBoardSessionList)
	in.DeepCopyInto(out)
	return out
}

func (in *TensorBoardSessionList) DeepCopyObject() runtime.Object {
	if c := in.DeepCopy(); c != nil {
		return c
	}
	return nil
}

func (in *TensorBoardSessionSpec) DeepCopyInto(out *TensorBoardSessionSpec) {
	*out = *in
	if in.ImagePullSecrets != nil {
		out.ImagePullSecrets = append([]string(nil), in.ImagePullSecrets...)
	}
	if in.EndTime != nil {
		out.EndTime = in.EndTime.DeepCopy()
	}
	if in.ExpiresAt != nil {
		out.ExpiresAt = in.ExpiresAt.DeepCopy()
	}
}

func (in *TensorBoardSessionSpec) DeepCopy() *TensorBoardSessionSpec {
	if in == nil {
		return nil
	}
	out := new(TensorBoardSessionSpec)
	in.DeepCopyInto(out)
	return out
}

func (in *TensorBoardSessionStatus) DeepCopyInto(out *TensorBoardSessionStatus) {
	*out = *in
	if in.CleanupCompleteTime != nil {
		out.CleanupCompleteTime = in.CleanupCompleteTime.DeepCopy()
	}
	if in.LastReconcileTime != nil {
		out.LastReconcileTime = in.LastReconcileTime.DeepCopy()
	}
}

func (in *TensorBoardSessionStatus) DeepCopy() *TensorBoardSessionStatus {
	if in == nil {
		return nil
	}
	out := new(TensorBoardSessionStatus)
	in.DeepCopyInto(out)
	return out
}
