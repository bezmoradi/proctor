FROM golang:1.27.5-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f AS build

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
