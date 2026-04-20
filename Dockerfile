# ---- build ----
FROM --platform=$BUILDPLATFORM golang:1.20-alpine AS build
WORKDIR /src

ARG TARGETOS
ARG TARGETARCH

# cache deps
COPY go.mod go.sum ./
RUN go mod download

# copy source
COPY . .

# build
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64} go build -o /out/alerthub ./cmd/alerthub

# ---- runtime ----
FROM gcr.io/distroless/base-debian12:debug
WORKDIR /app
COPY --from=build /out/alerthub /app/alerthub
COPY --from=build /src/web/static /app/web/static
COPY --from=build /src/migrations /app/migrations

# puerto del server
EXPOSE 8080

USER 65532:65532
ENTRYPOINT ["/app/alerthub"]
