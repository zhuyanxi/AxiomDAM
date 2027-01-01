FROM node:24-alpine AS frontend
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/index.html web/vite.config.ts web/tsconfig.json ./
COPY web/src ./src
COPY web/public ./public
RUN npm run build
COPY scripts/licenses.mjs /src/scripts/licenses.mjs
RUN node /src/scripts/licenses.mjs /out/licenses/npm

FROM nginx:1.29-alpine AS frontend-runtime
COPY --from=frontend --chown=101:101 /src/web/dist/ /usr/share/nginx/html/
COPY web/nginx.conf /etc/nginx/nginx.conf
COPY LICENSE /usr/share/licenses/axiomdam/LICENSE
COPY TRADEMARK.md /usr/share/licenses/axiomdam/TRADEMARK.md
COPY THIRD_PARTY_NOTICES.md /usr/share/licenses/axiomdam/THIRD_PARTY_NOTICES.md
COPY --from=frontend /out/licenses/npm /usr/share/licenses/axiomdam/npm
USER 101:101
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 CMD ["wget", "-q", "--spider", "http://127.0.0.1:8080/healthz"]

FROM golang:1.27.5-alpine AS backend-build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY web/embed.go ./web/embed.go
COPY --from=frontend /src/web/dist ./web/dist
ARG VERSION=0.2.0
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION#v}" -o /out/axiomdam ./cmd/axiomdam
RUN go run github.com/google/go-licenses/v2@v2.0.1 save ./cmd/axiomdam --save_path=/out/licenses/go --ignore=github.com/axiomdam/axiomdam --ignore=github.com/timzifer/cera/internal/stdfont
RUN cera_module="$(go list -m -f '{{.Dir}}' github.com/timzifer/cera)" && mkdir -p /out/licenses/go/cera-standard-fonts && cp "$cera_module/internal/stdfont/LICENSE-DejaVu" "$cera_module/internal/stdfont/LICENSE-TeXGyre" /out/licenses/go/cera-standard-fonts/
RUN mkdir -p /out/data && chmod 0700 /out/data

FROM gcr.io/distroless/static-debian13:nonroot AS backend-runtime
COPY --from=backend-build /out/axiomdam /axiomdam
COPY --from=backend-build /out/licenses/go /licenses/go
COPY --from=frontend /out/licenses/npm /licenses/npm
COPY --from=backend-build --chown=65532:65532 /out/data /data
COPY LICENSE /LICENSE
COPY TRADEMARK.md /TRADEMARK.md
USER 65532:65532
ENV AXIOMDAM_ADDR=0.0.0.0:8080 AXIOMDAM_DATA_DIR=/data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 CMD ["/axiomdam", "healthcheck"]
ENTRYPOINT ["/axiomdam"]
CMD ["serve"]