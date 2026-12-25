# Reference load tools and brench in one Linux image, so every tool runs in
# the same VM against the same target. Build from the repository root:
#   docker build -f docs/case-studies/reference-tools/Dockerfile -t brench-ref .
# The reference tools are their projects' official release binaries; wrk2 has
# no releases and is built from source (see build-wrk2.sh).
FROM golang:1.27.5
RUN apt-get update && apt-get install -y --no-install-recommends \
      build-essential git libssl-dev zlib1g-dev libluajit-5.1-dev luajit util-linux procps ca-certificates curl \
    && rm -rf /var/lib/apt/lists/*
ARG OHA=v1.17.0
ARG K6=v2.4.0
ARG VEGETA=12.13.0
ARG GHZ=v0.121.0
ARG WRK2=44a94c17d8e6a0bac8559b53da76848e430cb7a7
RUN set -e; a=$(dpkg --print-architecture); mkdir -p /tools; cd /tmp \
    && curl -fsSL -o /tools/oha https://github.com/hatoo/oha/releases/download/${OHA}/oha-linux-$a && chmod +x /tools/oha \
    && curl -fsSL https://github.com/grafana/k6/releases/download/${K6}/k6-${K6}-linux-$a.tar.gz | tar -xz && mv k6-${K6}-linux-$a/k6 /tools/ \
    && curl -fsSL https://github.com/tsenart/vegeta/releases/download/v${VEGETA}/vegeta_${VEGETA}_linux_$a.tar.gz | tar -xz vegeta && mv vegeta /tools/ \
    && curl -fsSL https://github.com/bojand/ghz/releases/download/${GHZ}/ghz-linux-$a.tar.gz | tar -xz ghz && mv ghz /tools/
COPY docs/case-studies/reference-tools/build-wrk2.sh /build-wrk2.sh
RUN sh /build-wrk2.sh ${WRK2}
COPY . /src
RUN cd /src && go build -trimpath -o /tools/brench . && go build -o /tools/target ./scripts/target && go build -o /tools/grpctarget ./scripts/grpctarget
ENV PATH=/tools:$PATH
WORKDIR /work
