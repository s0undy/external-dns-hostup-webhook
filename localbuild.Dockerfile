# Dockerfile used for local test builds.
FROM --platform=${TARGETARCH} gcr.io/distroless/static-debian12:nonroot
ARG TARGETARCH
LABEL org.opencontainers.image.description="TEST HostUp DNS webhook"
USER 20000:20000
ADD --chmod=555 \
	build/bin/external-dns-hostup-webhook-${TARGETARCH} \
	/opt/external-dns-hostup-webhook/bin/webhook
ENTRYPOINT ["/opt/external-dns-hostup-webhook/bin/webhook"]
