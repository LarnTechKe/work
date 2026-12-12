FROM node:22-alpine AS frontend
WORKDIR /app/webui/frontend
COPY webui/frontend/package.json webui/frontend/package-lock.json ./
RUN npm ci
COPY webui/frontend/ ./
RUN npm run build

FROM golang:1.27-alpine AS builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=frontend /app/webui/internal/assets/build/ webui/internal/assets/build/
RUN CGO_ENABLED=0 go build -o /workwebui ./cmd/workwebui

FROM alpine:3.23
RUN apk add --no-cache ca-certificates
COPY --from=builder /workwebui /usr/local/bin/workwebui
COPY LICENSE THIRD_PARTY_NOTICES /usr/share/licenses/workwebui/
# Run as "nobody". The ID is numeric so Kubernetes can verify runAsNonRoot,
# and it matches the one deploy/k8s runs as. workwebui writes nothing to disk,
# so it needs no home directory and works on a read-only root filesystem. A
# mounted config file has to be readable by this user.
USER 65534:65534
EXPOSE 5040
ENTRYPOINT ["workwebui"]
