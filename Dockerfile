FROM golang:1.26-alpine AS build
FROM golang:1.26.12-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Build metadata reported by GET /healthz and GET /readyz. Pass these from CI
# or `docker build --build-arg VERSION=... --build-arg GIT_SHA=...`.
ARG VERSION=dev
ARG GIT_SHA=unknown
RUN CGO_ENABLED=0 go build \
    -ldflags "-X github.com/tetedu/tuitio-backend/internal/buildinfo.Version=${VERSION} -X github.com/tetedu/tuitio-backend/internal/buildinfo.Commit=${GIT_SHA}" \
    -o /out/tuitio-api ./cmd/api

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/tuitio-api /usr/local/bin/tuitio-api
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["tuitio-api"]
