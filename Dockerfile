# Dockerfile used by goreleaser.
FROM gcr.io/distroless/static-debian12:nonroot
ARG TARGETPLATFORM
USER 20000:20000
ADD --chmod=555 ${TARGETPLATFORM}/external-dns-hostup-webhook \
	/opt/external-dns-hostup-webhook/bin/webhook
ENTRYPOINT ["/opt/external-dns-hostup-webhook/bin/webhook"]
