.PHONY: test test-go test-python helm verify-release-images

ANALYSIS_IMAGE ?= primus-safe-training-analysis:hang-loglinks-20261119-v1
JOB_MANAGER_IMAGE ?= primus-safe-job-manager:pending-hang-merged-20261119-v1

verify-release-images:
	python3 hack/verify-release-images.py --analysis-image "$(ANALYSIS_IMAGE)" --job-manager-image "$(JOB_MANAGER_IMAGE)"

test: test-python test-go helm

test-python:
	python3 -m unittest discover -s parser/tests -v

test-go:
	go test ./...

helm:
	helm lint charts/training-analysis
	helm template training-analysis charts/training-analysis >/dev/null

