package view

type TensorBoardConfigRequest struct {
	Enabled         bool   `json:"enabled"`
	LogDir          string `json:"logDir"`
	ResourceVersion string `json:"resourceVersion"`
}

type TensorBoardStatusResponse struct {
	Enabled              bool   `json:"enabled"`
	Phase                string `json:"phase"`
	Message              string `json:"message,omitempty"`
	LogDir               string `json:"logDir,omitempty"`
	ViewerAvailable      bool   `json:"viewerAvailable"`
	ResourceVersion      string `json:"resourceVersion,omitempty"`
	CanUpdateTensorBoard bool   `json:"canUpdateTensorBoard"`
}

type TensorBoardViewerGrantResponse struct {
	BootstrapURL string `json:"bootstrapUrl"`
}
