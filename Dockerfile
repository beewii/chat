FROM node:26.14.0-bookworm-slim@sha256:c54438ba7af5c051f986abcbd084d07111a0c442343f3c27941806a4dddcb57c AS assets

WORKDIR /src
COPY package.json package-lock.json ./
COPY scripts ./scripts
RUN npm ci
COPY assets/css/globals.css assets/css/tw-animate.css assets/css/shadcn-tailwind.css ./assets/css/
COPY assets/css/theme ./assets/css/theme
COPY internal ./internal
COPY plugins ./plugins
RUN npm run assets:vendor && npm run css:build

FROM golang:1.27.4-bookworm@sha256:ce59b41415e2524ae99926fe1f37ce48ba8c194dcbd2a56a65436cdcefa2bd34 AS build

WORKDIR /src
# Only the dependency files key these layers, so a source change keeps them.
COPY go.mod go.sum Makefile ./
# The replace target of the plugin SDK must exist before go mod download.
COPY pkg/pluginsdk/go.mod pkg/pluginsdk/go.sum ./pkg/pluginsdk/
RUN go mod download
RUN make tools/templ/bin/templ tools/shadcn-templ/bin/shadcn-templ
# Same flags as the final build, which reuses this compilation.
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath std
# Only what the binary embeds and compiles, so a documentation change rebuilds nothing.
COPY components.json ./
COPY assets ./assets
COPY cmd ./cmd
COPY internal ./internal
COPY pkg ./pkg
COPY --from=assets /src/assets/css/output.css ./assets/css/output.css
COPY --from=assets /src/assets/vendor ./assets/vendor
RUN make generate

ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_DATE=unknown
RUN CGO_ENABLED=0 GOOS=linux go build \
    -trimpath \
    -ldflags="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.date=${BUILD_DATE}" \
    -o /out/chat \
    ./cmd/chat

# The pseudonymization preview models, the go-anon CRF models of
# PSEUDONYMIZATION_LANGUAGES (signed manifest, SHA-256 per file) and the
# indecis model (about 310 MB, pinned size and SHA-256 per file), are fetched
# into a BuildKit cache, so a rebuild downloads only what changed. The copy is
# made readable by the nonroot runtime user. go-anon is GPL-3.0, indecis and
# indecis-ner are MIT: their licenses ship with the image.
ARG PSEUDONYMIZATION_LANGUAGES=fr
RUN --mount=type=cache,target=/var/cache/chat-models \
    CHAT_PSEUDONYMIZATION_MODELS_DIR=/var/cache/chat-models CHAT_PSEUDONYMIZATION_LANGUAGES=${PSEUDONYMIZATION_LANGUAGES} \
    CHAT_PSEUDONYMIZATION_ENGINES=crf,indecis \
    /out/chat pseudonymization fetch \
    && mkdir -p /out/models /out/licenses \
    && cp -a /var/cache/chat-models/. /out/models/ \
    && find /out/models \( -name '.lock-*' -o -name '*.part' \) -delete \
    && chmod -R a+rX /out/models \
    && cp "$(go list -m -f '{{.Dir}}' github.com/bornholm/go-anon)/LICENSE.md" /out/licenses/go-anon-LICENSE.md \
    && cp "$(go list -m -f '{{.Dir}}' github.com/bornholm/indecis)/LICENSE" /out/licenses/indecis-LICENSE \
    && cp "$(go list -m -f '{{.Dir}}' github.com/bornholm/indecis-ner)/LICENSE" /out/licenses/indecis-ner-LICENSE

# After the server and the models, so a plugin change keeps the layers above.
# Same flags as make plugin-%.
COPY plugins ./plugins
# Plugin templates are generated here, after the server layers.
RUN make generate
RUN set -e; mkdir -p /out/plugins; \
    for main in plugins/*/main.go; do \
        [ -e "$main" ] || continue; \
        name="${main#plugins/}"; name="${name%/main.go}"; \
        CGO_ENABLED=0 GOOS=linux go build -trimpath -o "/out/plugins/$name" "./plugins/$name"; \
    done

FROM gcr.io/distroless/static-debian13:nonroot@sha256:e2e927ec666bae08560abb3c55d0659eceabb657f56b6782ab500a9fc7f555e3

COPY --from=build /out/licenses /usr/share/doc/chat/
COPY --from=build /out/models /usr/share/chat/models
COPY --from=build /out/chat /chat
# Root-owned and read-only: the nonroot user runs the plugins but cannot
# change them, which the plugin scan also requires.
COPY --from=build --chown=0:0 --chmod=0555 /out/plugins/ /plugins/
ARG PSEUDONYMIZATION_LANGUAGES=fr
ENV CHAT_PSEUDONYMIZATION_MODELS_DIR=/usr/share/chat/models \
    CHAT_PSEUDONYMIZATION_LANGUAGES=${PSEUDONYMIZATION_LANGUAGES} \
    CHAT_PSEUDONYMIZATION_ENGINES=crf,indecis \
    CHAT_PLUGINS_DIR=/plugins
EXPOSE 8080 8443
USER nonroot:nonroot
ENTRYPOINT ["/chat"]
CMD ["serve"]
