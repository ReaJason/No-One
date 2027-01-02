ARG AUDIT_BASE_IMAGE=tomcat:9.0.123-jdk8-temurin-jammy
FROM ${AUDIT_BASE_IMAGE}

RUN arch="$(dpkg --print-architecture)" \
    && probe_url="http://archive.ubuntu.com/ubuntu/dists/jammy/Release" \
    && if [ "$arch" != "amd64" ]; then probe_url="http://ports.ubuntu.com/ubuntu-ports/dists/jammy/Release"; fi \
    && if ! curl -fsSI --connect-timeout 3 --max-time 5 "$probe_url" >/dev/null 2>&1; then \
        for f in /etc/apt/sources.list /etc/apt/sources.list.d/*.sources; do \
            [ -f "$f" ] || continue; \
            sed -i 's|http://ports.ubuntu.com/ubuntu-ports/|https://mirrors.aliyun.com/ubuntu-ports/|g; s|http://archive.ubuntu.com/ubuntu/|https://mirrors.aliyun.com/ubuntu/|g; s|http://security.ubuntu.com/ubuntu/|https://mirrors.aliyun.com/ubuntu/|g' "$f"; \
        done; \
    fi \
    && apt-get update \
    && apt-get install -y --no-install-recommends sudo libcap2-bin python3 openssl curl \
    && rm -rf /var/lib/apt/lists/* \
    && useradd -m -u 1000 -s /bin/bash labuser \
    && useradd -m -u 1001 -s /bin/bash svcuser \
    && echo "labuser ALL=(svcuser) NOPASSWD: /usr/bin/id" > /etc/sudoers.d/noone-lab \
    && chmod 0440 /etc/sudoers.d/noone-lab \
    && cp /bin/echo /usr/local/bin/cap-echo-demo \
    && setcap cap_net_bind_service+ep /usr/local/bin/cap-echo-demo \
    && mkdir -p /var/run/secrets/kubernetes.io/serviceaccount /opt/audit \
    && printf 'noone-lab-k8s-sa-test-token' > /var/run/secrets/kubernetes.io/serviceaccount/token \
    && printf 'lab-audit-ns' > /var/run/secrets/kubernetes.io/serviceaccount/namespace \
    && openssl req -x509 -newkey rsa:2048 -nodes -days 365 \
         -keyout /opt/audit/k8s.key \
         -out /var/run/secrets/kubernetes.io/serviceaccount/ca.crt \
         -subj "/CN=127.0.0.1" \
         -addext "subjectAltName=IP:127.0.0.1,DNS:localhost" 2>/dev/null \
    && chmod 644 /var/run/secrets/kubernetes.io/serviceaccount/* \
    && chmod 600 /opt/audit/k8s.key \
    && chown -R labuser:labuser /usr/local/tomcat/logs /usr/local/tomcat/temp /usr/local/tomcat/work /usr/local/tomcat/webapps /opt/audit

COPY mock_k8s_api.py /opt/audit/mock_k8s_api.py
COPY entrypoint.sh /opt/audit/entrypoint.sh
RUN chmod +x /opt/audit/entrypoint.sh

USER labuser

ENTRYPOINT ["/opt/audit/entrypoint.sh"]
