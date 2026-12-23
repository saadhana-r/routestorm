FROM golang:1.26-bookworm AS build
ARG VERSION=dev
WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal
COPY presets ./presets
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /routestorm ./cmd/routestorm

FROM python:3.12-slim-bookworm
# The routers under test. Pinned, because results only describe these versions.
RUN pip install --no-cache-dir vllm-router==0.1.18.1 sgl-router==0.1.0
COPY --from=build /routestorm /usr/local/bin/routestorm
WORKDIR /work
ENTRYPOINT ["routestorm"]
CMD ["suite", "full"]
