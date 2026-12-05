FROM golang:1.27.4-bookworm@sha256:ce59b41415e2524ae99926fe1f37ce48ba8c194dcbd2a56a65436cdcefa2bd34 AS build

WORKDIR /src/simulators

COPY protocol/ /src/protocol/
COPY simulators/go.mod simulators/go.sum ./
RUN go mod download

COPY simulators/ ./
RUN CGO_ENABLED=0 GOOS=linux GOWORK=off go build -trimpath -o /out/proctor-sim ./cmd/proctor-sim

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab

COPY --from=build /out/proctor-sim /proctor-sim

EXPOSE 4318
ENTRYPOINT ["/proctor-sim", "otel", "--addr", "0.0.0.0:4318"]
