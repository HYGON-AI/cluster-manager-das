FROM golang:1.25.5 AS build
WORKDIR /src
ENV GOPROXY=https://goproxy.cn,direct
COPY go.mod go.sum* ./
RUN go mod download
COPY . .
RUN go mod tidy
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /training-notification ./cmd/training-notification

FROM alpine:3.20
RUN apk add --no-cache ca-certificates && adduser -D -u 65532 notifier
COPY --from=build /training-notification /usr/local/bin/training-notification
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/training-notification"]
