#!/bin/sh

OUT_DIR='auto-cert'
SERVER_CERT_DIR='/etc/nginx/certs'
ROOT_CA_NAME="${ROOTCA:=RootCa}"
LOCALHOST_CERT_NAME="${AUTOCERT:=shared}"
DOMAINS_EXT_FILE='domains.ext'
ROOT_CA_PATH="${SERVER_CERT_DIR}/${ROOT_CA_NAME}"
LOCALHOST_CERT_PATH="${OUT_DIR}/${LOCALHOST_CERT_NAME}"

_create_domains_ext() {
# Create new domains.ext file
cat <<EOF > $DOMAINS_EXT_FILE
authorityKeyIdentifier=keyid,issuer
basicConstraints=CA:FALSE
keyUsage = digitalSignature, nonRepudiation, keyEncipherment, dataEncipherment
extendedKeyUsage = serverAuth
subjectAltName = @alt_names
[alt_names]
EOF

# Get all domains from nginx config
LOCAL_DOMAINS=$(nginx -T 2>/dev/null | sed -nr "s/\sserver_name\s([^_ ]+);/\1/p" | uniq)

# Add localhost ans 127.0.0.1 to the list of domains
LOCAL_DOMAINS="$LOCAL_DOMAINS localhost 127.0.0.1"

# Iterate over LOCAL_DOMAINS and add lines to domains.ext
# IPv4 addresses must be IP SAN entries, otherwise clients do not match them
DNS_COUNTER=1
IP_COUNTER=1
for domain in $LOCAL_DOMAINS; do
    echo "Adding domain: $domain"
    if echo "$domain" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$'; then
        echo "IP.$IP_COUNTER = $domain" >> $DOMAINS_EXT_FILE
        IP_COUNTER=$((IP_COUNTER+1))
    else
        echo "DNS.$DNS_COUNTER = $domain" >> $DOMAINS_EXT_FILE
        DNS_COUNTER=$((DNS_COUNTER+1))
    fi
done
}

_generate_root_cert() {
  openssl req -x509 -nodes -new -sha256 -days 1024 -newkey rsa:2048 -keyout ${ROOT_CA_PATH}.key -out ${ROOT_CA_PATH}.pem -subj "/C=CZ/CN=Local-Dev-Root-CA"
  openssl x509 -outform pem -in ${ROOT_CA_PATH}.pem -out ${ROOT_CA_PATH}.crt
}

# Apple platforms (Safari, iOS) reject TLS server certificates valid for more
# than 825 days, see https://support.apple.com/en-us/103769
SHARED_CERT_DAYS=825

_generate_shared_cert() {
  openssl req -new -nodes -newkey rsa:2048 -keyout ${LOCALHOST_CERT_PATH}.key -out ${LOCALHOST_CERT_PATH}.csr -subj "/C=CZ/ST=Stateless/L=GingerbreadCity/O=Localhost-Certificates/CN=localhost.local"
  openssl x509 -req -sha256 -days ${SHARED_CERT_DAYS} -in ${LOCALHOST_CERT_PATH}.csr -CA ${ROOT_CA_PATH}.pem -CAkey ${ROOT_CA_PATH}.key -CAcreateserial -extfile ${DOMAINS_EXT_FILE} -out ${LOCALHOST_CERT_PATH}.crt

  # Copy and overwrite certificates to nginx certs dir. Each file goes to a
  # temporary file in the same dir first and then replaces the old file (mv
  # is atomic there): nginx never reads a partly written file, and each new
  # certificate is a new file (inode). nginx (ssl_object_cache_inheritable,
  # on by default since 1.27.4) keeps a certificate from the last reload when
  # the inode and the modification time (in seconds) of its file did not
  # change, so a cp into the old file in the same second is not loaded.
  cp "${LOCALHOST_CERT_PATH}.crt" "${SERVER_CERT_DIR}/${LOCALHOST_CERT_NAME}.crt.tmp"
  cp "${LOCALHOST_CERT_PATH}.key" "${SERVER_CERT_DIR}/${LOCALHOST_CERT_NAME}.key.tmp"
  mv -f "${SERVER_CERT_DIR}/${LOCALHOST_CERT_NAME}.key.tmp" "${SERVER_CERT_DIR}/${LOCALHOST_CERT_NAME}.key"
  mv -f "${SERVER_CERT_DIR}/${LOCALHOST_CERT_NAME}.crt.tmp" "${SERVER_CERT_DIR}/${LOCALHOST_CERT_NAME}.crt"
}

_init() {
  if [ ! -d "${OUT_DIR}" ]; then
      mkdir ${OUT_DIR}
  fi

  if [ ! -d "${SERVER_CERT_DIR}" ]; then
      mkdir ${SERVER_CERT_DIR}
  fi

  if [ ! -f "${ROOT_CA_PATH}.crt" ]; then
      echo "Generating root certificate..."
      _generate_root_cert
  fi
}

_init

echo "Regenerating shared certificate"
_create_domains_ext
_generate_shared_cert

rm $DOMAINS_EXT_FILE
