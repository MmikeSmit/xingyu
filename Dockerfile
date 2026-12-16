FROM node:22-alpine AS frontend_builder
WORKDIR /web
COPY frontend/package.json ./
RUN npm install
COPY frontend/ ./
RUN npm run build

FROM golang:1.24-alpine AS backend_builder
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/cdk-server ./cmd/server

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=backend_builder /out/cdk-server /app/cdk-server
COPY --from=frontend_builder /web/dist /app/frontend_dist
ENV APP_ENV=production \
    PORT=8080 \
    FRONTEND_DIST_DIR=/app/frontend_dist
EXPOSE 8080
ENTRYPOINT ["/app/cdk-server"]
