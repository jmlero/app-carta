FROM docker.io/library/golang:1.27.1-alpine3.24 AS build
WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -o /out/carta ./cmd/carta

FROM docker.io/library/alpine:3.24.2
RUN apk add --no-cache git \
    && addgroup -g 1000 carta \
    && adduser -D -u 1000 -G carta carta \
    && mkdir /projects \
    && git config --system --add safe.directory '/projects/*'
COPY --from=build /out/carta /usr/local/bin/carta
ENV GIT_OPTIONAL_LOCKS=0
USER 1000:1000
EXPOSE 4848
ENTRYPOINT ["/usr/local/bin/carta"]
CMD ["serve", "--projects", "/projects", "--host", "0.0.0.0"]
