# Release image, built by GoReleaser (dockers_v2 in .goreleaser.yaml): the build
# context holds the binaries it already compiled, one directory per platform.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5

ARG TARGETPLATFORM
COPY ${TARGETPLATFORM}/tagctl /usr/local/bin/tagctl

USER nonroot:nonroot
WORKDIR /home/nonroot

ENTRYPOINT ["/usr/local/bin/tagctl"]
