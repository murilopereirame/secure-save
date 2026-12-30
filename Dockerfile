FROM --platform=$BUILDPLATFORM node:24-alpine AS web
WORKDIR /src
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS app
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY main.go ./
COPY internal/ internal/
COPY --from=web /src/dist/ web/dist/
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /secure-save .

FROM restic/restic:0.20.0 AS restic

FROM scratch
COPY --from=restic /usr/bin/restic /usr/bin/restic
COPY --from=app /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=app /secure-save /usr/bin/secure-save
ENV PATH=/usr/bin
USER 1000:1000
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s CMD ["/usr/bin/secure-save", "-healthcheck"]
ENTRYPOINT ["/usr/bin/secure-save"]
