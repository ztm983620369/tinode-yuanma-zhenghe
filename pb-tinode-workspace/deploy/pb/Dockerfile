FROM golang:1.25-alpine AS build

WORKDIR /src

# Keep build image minimal, but ensure git is available for some module downloads (if needed).
RUN apk add --no-cache ca-certificates git

# Copy sources (PocketBase is referenced via a local replace in pb-tinode/go.mod).
COPY pocketbase/ /src/pocketbase/
COPY pb-tinode/ /src/pb-tinode/

WORKDIR /src/pb-tinode

ARG HTTP_PROXY
ARG HTTPS_PROXY
ARG ALL_PROXY
ARG NO_PROXY

ENV HTTP_PROXY=${HTTP_PROXY}
ENV HTTPS_PROXY=${HTTPS_PROXY}
ENV ALL_PROXY=${ALL_PROXY}
ENV NO_PROXY=${NO_PROXY}

ARG GOPROXY
ENV GOPROXY=${GOPROXY:-https://proxy.golang.org,direct}

RUN --mount=type=cache,target=/go/pkg/mod \
	--mount=type=cache,target=/root/.cache/go-build \
	CGO_ENABLED=0 go build -o /out/pb-tinode .

FROM alpine:3.22

RUN apk add --no-cache ca-certificates

WORKDIR /pb

COPY --from=build /out/pb-tinode /pb/pb-tinode

EXPOSE 8090

ENTRYPOINT ["/pb/pb-tinode"]
CMD ["serve", "--http", "0.0.0.0:8090"]
