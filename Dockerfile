FROM php:8.3-cli
RUN apt-get update && apt-get install -y --no-install-recommends git procps && rm -rf /var/lib/apt/lists/*
COPY scripts/docker-entry.sh /usr/local/bin/tether-entry
RUN chmod +x /usr/local/bin/tether-entry
WORKDIR /workspace
