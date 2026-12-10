#!/bin/bash
set -x
set -euo pipefail

VM_IP=$1

mkdir -p ~/registry

# Generate the private key/cert
openssl req -x509 -newkey rsa:4096 -sha256 -days 3650 -nodes  -keyout ~/registry/registry.key -out ~/registry/registry.crt -subj "/CN=registry"  -addext "subjectAltName=DNS:registry,DNS:localhost,IP:$VM_IP"

openssl x509 -in ~/registry/registry.crt -out ~/registry/registry.pem -outform PEM

if [[ "${DKMS_MODE:-}" == "true" ]]; then
    cp ~/registry/registry.pem /usr/local/share/ca-certificates/registry.crt
    update-ca-certificates
else
    sudo mv ~/registry/registry.pem /etc/pki/ca-trust/source/anchors/
    update-ca-trust
fi

# The registry certificate is regenerated on every cluster rebuild. Installing
# the CA in the system trust store is not enough for pushes: a long-running
# `podman system service` caches the previously loaded cert pool in memory, so
# pushes against the fresh certificate fail with x509 "certificate signed by
# unknown authority" until that service happens to restart. Podman reads the
# per-registry CA in /etc/containers/certs.d from disk on every push instead,
# which works for freshly generated certificates without restarting anything.
CERTS_D_DIR="/etc/containers/certs.d/$VM_IP"
mkdir -p "$CERTS_D_DIR"
cp ~/registry/registry.crt "$CERTS_D_DIR/ca.crt"

podman run -d \
  --restart=always \
  --name registry \
  --replace \
  -v ~/registry:/certs:Z \
  -e REGISTRY_HTTP_ADDR=0.0.0.0:443 \
  -e REGISTRY_HTTP_TLS_CERTIFICATE=/certs/registry.crt \
  -e REGISTRY_HTTP_TLS_KEY=/certs/registry.key \
  -p 443:443 \
  registry:2

