FROM --platform=$BUILDPLATFORM node:26-alpine AS panel
WORKDIR /build/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS backend
WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download
COPY internal/ ./internal/
COPY cmd/ ./cmd/
COPY web/assets_embed.go ./web/assets_embed.go
COPY --from=panel /build/web/dist/ ./web/dist/
ARG VERSION=dev
ARG TARGETOS
ARG TARGETARCH
# Keep the old executable link for health checks in existing Compose deployments.
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -tags production -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /aiosources ./cmd/aiosources \
    && mkdir -p /runtime/data/providers /runtime/tmp \
    && chmod 700 /runtime/data /runtime/data/providers \
    && chmod 1777 /runtime/tmp \
    && ln -s /aiosources /runtime/aiosource

# Only the package entries of the copied files are kept, so that vulnerability
# scanners see them in the final image.
FROM alpine:3.25 AS pgtools
RUN apk add --no-cache postgresql19-client \
    && mkdir -p /pgtools-root/usr/bin /pgtools-root/lib /pgtools-root/usr/lib \
    && cp -L "$(command -v pg_dump)" /pgtools-root/usr/bin/pg_dump \
    && cp -L "$(command -v pg_restore)" /pgtools-root/usr/bin/pg_restore \
    && for bin in /pgtools-root/usr/bin/pg_dump /pgtools-root/usr/bin/pg_restore; do \
         ldd "$bin" | awk '{for(i=1;i<=NF;i++) if ($i ~ /^\//) print $i}' | sort -u | while read -r lib; do \
           mkdir -p "/pgtools-root$(dirname "$lib")" && cp -L "$lib" "/pgtools-root$lib"; \
         done; \
       done \
    && for ld in /lib/ld-musl-*.so.1; do cp -L "$ld" "/pgtools-root$ld"; done \
    && for lib in $(find /pgtools-root/lib /pgtools-root/usr/lib -type f); do \
         case "${lib##*/}" in \
           ld-musl-*.so.1|libcrypto.so.3|liblz4.so.1|libpq.so.5|libssl.so.3|libz.so.1|libzstd.so.1) ;; \
           *) echo "Add the license notice for $lib to cmd/gennotices, then allow it here" >&2; exit 1 ;; \
         esac; \
       done \
    && for file in $(find /pgtools-root -type f); do \
         apk info -qW "$(realpath "${file#/pgtools-root}")" || exit 1; \
       done > /tmp/packages \
    && mkdir -p /pgtools-root/etc /pgtools-root/lib/apk/db \
    && cp /etc/alpine-release /pgtools-root/etc/ \
    && awk 'NR == FNR { copied["P:" $0]; next } $2 in copied { print; delete copied[$2] } END { for (name in copied) exit 1 }' \
         /tmp/packages FS='\n' RS= ORS='\n\n' /lib/apk/db/installed > /pgtools-root/lib/apk/db/installed \
    && chroot /pgtools-root /usr/bin/pg_dump --version \
    && chroot /pgtools-root /usr/bin/pg_restore --version

FROM scratch
COPY --from=backend /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=pgtools /pgtools-root/ /
COPY --from=backend /aiosources /aiosources
COPY --from=backend --chown=65532:65532 /runtime/ /
COPY LICENSE /usr/share/licenses/aiosources/LICENSE
COPY web/public/THIRD-PARTY-NOTICES.txt /usr/share/licenses/aiosources/THIRD-PARTY-NOTICES.txt
ENV DATA_DIR=/data \
    PROVIDERS_DIR=/data/providers \
    BIND=0.0.0.0:7000 \
    PATH=/usr/bin:/bin \
    SSL_CERT_FILE=/etc/ssl/certs/ca-certificates.crt
WORKDIR /data
USER 65532:65532
EXPOSE 7000
HEALTHCHECK --interval=30s --timeout=15s --start-period=30s CMD ["/aiosources", "healthcheck"]
ENTRYPOINT ["/aiosources"]
CMD ["serve"]
