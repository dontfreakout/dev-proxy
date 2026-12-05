FROM nginxproxy/nginx-proxy:1.11.8@sha256:6beb526d2ade3ade6581a7e0718369bb875a92379c182bf87d3556e7d268f39b
LABEL version="1.3.0-dev.2"

# Keeps the 1.2.x behavior and silences the upstream startup warning
ENV TRUST_DOWNSTREAM_PROXY=true

RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    jq \
    && rm -rf /var/lib/apt/lists/*

COPY ./src/dev_proxy.conf /etc/nginx/conf.d/dev_proxy.conf
COPY ./src/proxy.conf /etc/nginx/proxy.conf
COPY ./src/toplevel.conf /etc/nginx/toplevel.conf.d/dev-proxy.conf

# Vhost page
COPY ./src/html /app/html

RUN mkdir -p /etc/nginx/certs

COPY ./src/dev-proxy.tmpl \
     ./src/auto-cert.sh \
     ./src/check-root-ca.sh \
     ./src/notify-listener.sh \
     ./src/show-vhosts.sh \
     ./src/dev-proxy-entrypoint.sh \
     ./src/Procfile \
     /app/
RUN chmod +x /app/*.sh

# Checked one-line edits to the upstream template: the build fails if one
# does not apply.
COPY ./src/build/edit-template.sh /tmp/edit-template.sh
RUN bash /tmp/edit-template.sh /app/nginx.tmpl && rm /tmp/edit-template.sh

# A new ENTRYPOINT resets the inherited CMD, so declare the upstream one again
# (the upstream entrypoint runs its init only for this exact command).
ENTRYPOINT ["/app/dev-proxy-entrypoint.sh"]
CMD ["forego", "start", "-r"]
