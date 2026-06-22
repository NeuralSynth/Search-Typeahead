FROM golang:1.25-alpine AS build
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /out/server ./cmd/server
RUN CGO_ENABLED=0 GOOS=linux go build -o /out/loader ./cmd/loader

FROM alpine:3.20
WORKDIR /app

COPY --from=build /out/server /app/server
COPY --from=build /out/loader /app/loader
COPY static ./static

EXPOSE 8080
ENTRYPOINT ["/app/server"]
