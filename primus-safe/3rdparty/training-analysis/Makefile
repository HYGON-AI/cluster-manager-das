.PHONY: test test-go test-python helm

test: test-python test-go helm

test-python:
	python3 -m unittest discover -s parser/tests -v

test-go:
	go test ./...

helm:
	helm lint charts/training-analysis
	helm template training-analysis charts/training-analysis >/dev/null

