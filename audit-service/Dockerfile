# Build stage
FROM golang:1.25-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/audit-service .

# Runtime stage
FROM alpine:3.20
RUN adduser -D -u 10001 app
COPY --from=builder /out/audit-service /app/audit-service
USER 10001
EXPOSE 8082
ENTRYPOINT ["/app/audit-service"]
