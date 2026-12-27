FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /halfband . && mkdir /data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /halfband /halfband
COPY --from=build --chown=nonroot:nonroot /data /data
ENV HALFBAND_ADDR=0.0.0.0:8080 HALFBAND_DB=/data/halfband.db
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["/halfband"]
