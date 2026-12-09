# Define argument for linker flags
ARG LDFLAGS=-s -w

# Build the React UI in a Node stage so the Go builder can embed it.
# Pinned to $BUILDPLATFORM: the bundle is arch-independent, so building it
# once natively beats rebuilding it under QEMU for every target platform.
FROM --platform=$BUILDPLATFORM node:22-alpine AS react-ui-builder
WORKDIR /ui
COPY api/react-ui/package.json api/react-ui/package-lock.json ./
RUN npm ci
COPY api/react-ui/ ./
RUN npm run build

# Use a temporary build image based on Golang alpine
ARG GO_VERSION=1.27.5
FROM golang:${GO_VERSION}-alpine as builder

# Set environment variables: linker flags and disable CGO
ENV LDFLAGS=$LDFLAGS CGO_ENABLED=0

# Add the current directory contents to the work directory in the container
ADD . /work

# Set the current work directory inside the container
WORKDIR /work

# Bring in the built UI so //go:embed finds it
COPY --from=react-ui-builder /ui/dist /work/api/react-ui/dist

# Install git and build the edgevpn binary with the provided linker flags
# --no-cache flag ensures the package cache isn't stored in the layer, reducing image size
RUN apk add --no-cache git && \
    go build -ldflags="$LDFLAGS" -o edgevpn

# TODO: move to distroless

# Use a new, clean alpine image for the final stage
FROM alpine

# Copy the edgevpn binary from the builder stage to the final image
COPY --from=builder /work/edgevpn /usr/bin/edgevpn

# Define the command that will be run when the container is started
ENTRYPOINT ["/usr/bin/edgevpn"]
