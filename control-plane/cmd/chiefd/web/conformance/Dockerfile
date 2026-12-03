# chief-conformance:cdt-714 (SPEC-048 M4) — the maintainer's approved build,
# recorded verbatim (CDT-714 Linear, 2026-12-02). Build is a maintainer
# action: no CI lane builds this image. The base digest and the chromium
# version gate MUST NOT be altered.
FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0
RUN apt-get update \
 && apt-get install -y --no-install-recommends chromium fonts-dejavu-core ca-certificates jq \
 && rm -rf /var/lib/apt/lists/* \
 && v=$(dpkg-query -W -f='${Version}' chromium) \
 && dpkg --compare-versions "$v" ge "156.0.8078.114" || { echo "chromium $v is older than 156.0.8078.114"; exit 1; }
RUN useradd -u 1000 -m chief
USER 1000:1000
WORKDIR /work
