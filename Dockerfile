# One image, one process: the Go server with the Next.js app embedded.
#   docker build -t bugsentry .
#   docker run -p 8080:8080 -v bugsentry-data:/data -e BUGSENTRY_APP_URL=https://bugsentry.example.com bugsentry

FROM node:20-bookworm-slim AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN BUGSENTRY_EMBED=1 npx next build

FROM golang:1.24-bookworm AS server
WORKDIR /src/backend
COPY backend/go.mod ./
RUN go mod download
COPY backend/ ./
COPY --from=web /src/web/.next-embed/ ./internal/webui/dist/
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/bugsentry ./cmd/server \
 && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/bugsentry-cli ./cmd/bugsentry
# an empty data dir owned by the runtime user; a new volume at /data copies it,
# ownership included, so the non-root server can write there
RUN mkdir -p /out/data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=server /out/bugsentry /out/bugsentry-cli /usr/local/bin/
COPY --from=server --chown=nonroot:nonroot /out/data /data
ENV BUGSENTRY_ADDR=0.0.0.0:8080 BUGSENTRY_DATA=/data
VOLUME /data
EXPOSE 8080
USER nonroot
ENTRYPOINT ["/usr/local/bin/bugsentry"]
