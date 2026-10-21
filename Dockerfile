FROM node:26.10.0-bookworm-slim@sha256:662933cf47f013bc8e4beb31a6116448427a82057ba7c42c97e4c5ba766504c2 AS assets

WORKDIR /src
COPY package.json package-lock.json ./
COPY scripts ./scripts
RUN npm ci
COPY assets/css/globals.css assets/css/tw-animate.css assets/css/shadcn-tailwind.css ./assets/css/
COPY assets/css/theme ./assets/css/theme
COPY internal ./internal
RUN npm run assets:vendor && npm run css:build

FROM golang:1.27.3-bookworm@sha256:32fa283222e2905d9fee971f60c842e5c815fdc036cf7ea599bf36bd7ca8f67f AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=assets /src/assets/css/output.css ./assets/css/output.css
COPY --from=assets /src/assets/vendor/htmx.min.js ./assets/vendor/htmx.min.js
COPY --from=assets /src/assets/vendor/fonts ./assets/vendor/fonts
RUN make generate

ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_DATE=unknown
RUN CGO_ENABLED=0 GOOS=linux go build \
    -trimpath \
    -ldflags="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.date=${BUILD_DATE}" \
    -o /out/chat \
    ./cmd/chat

FROM gcr.io/distroless/static-debian13:nonroot@sha256:e2e927ec666bae08560abb3c55d0659eceabb657f56b6782ab500a9fc7f555e3

COPY --from=build /out/chat /chat
EXPOSE 8080 8443
USER nonroot:nonroot
ENTRYPOINT ["/chat"]
CMD ["serve"]
