FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/wallet-api ./cmd/api \\
 && CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/seed-demo ./cmd/seed-demo

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /
COPY --from=build /out/wallet-api /wallet-api
COPY --from=build /out/seed-demo /seed-demo
EXPOSE 8080
ENTRYPOINT ["/wallet-api"]
