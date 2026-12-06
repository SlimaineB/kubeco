FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
ARG COMMIT=unknown
ARG DATE=unknown
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X github.com/slim/kubeco/internal/version.Version=${VERSION} -X github.com/slim/kubeco/internal/version.Commit=${COMMIT} -X github.com/slim/kubeco/internal/version.Date=${DATE}" \
    -o /out/kubeco ./cmd/kubeco
RUN CGO_ENABLED=0 go build -trimpath -o /out/mock-opencost ./cmd/mock-opencost

FROM gcr.io/distroless/static-debian12:nonroot AS kubeco
COPY --from=build /out/kubeco /kubeco
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/kubeco"]
CMD ["all"]

FROM gcr.io/distroless/static-debian12:nonroot AS mock
COPY --from=build /out/mock-opencost /mock-opencost
EXPOSE 9003
USER nonroot:nonroot
ENTRYPOINT ["/mock-opencost"]
