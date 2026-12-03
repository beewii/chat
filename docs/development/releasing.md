# Releasing

`make release RELEASE=patch` (or `minor`, `major`, or an explicit
`vX.Y.Z[-prerelease]`) runs `scripts/release.sh`. On a `main` without
uncommitted changes and equal to `origin/main`, it computes the next version
from the latest stable `vX.Y.Z` tag, refuses a version that is not greater or
already exists, asks for confirmation (`RELEASE_YES=1` skips it), then pushes
two annotated tags on the same commit atomically: `vX.Y.Z` for the
application and `pkg/pluginsdk/vX.Y.Z`, so that third-party plugins can
`go get` the SDK at that version. A v2 or later release needs the SDK module
path to end in `/v2` first.

The `vX.Y.Z` tag starts the release workflow, which publishes the container
image; see [Deployment](../operations/deployment.md#published-image).
