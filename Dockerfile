# Multi-stage build: static Go binary on distroless (CA certs + tzdata, nonroot user).
#   docker build --build-arg VERSION=1.2.3 -t restcli .
#   docker run --rm -v "$PWD:/work" -w /work restcli test.http
FROM golang:1.25 AS build
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" \
    -o /out/restcli ./cmd/restcli

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/restcli /usr/local/bin/restcli
ENTRYPOINT ["/usr/local/bin/restcli"]
