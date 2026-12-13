# Container image for the real-TUN IPv6 data-plane check.
#
# Build from the repository root:
#   docker build -f scripts/container/ipv6-e2e.Dockerfile -t fwdstack-ipv6-e2e .
#
# The runner needs --device /dev/net/tun and --cap-add NET_ADMIN; see
# scripts/container-ipv6-e2e.sh and docs/E2E.md.
FROM golang:1.23-alpine

RUN apk add --no-cache bash curl git iproute2 iputils python3

WORKDIR /src
