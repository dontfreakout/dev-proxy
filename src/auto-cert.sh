#!/bin/sh

OUT_DIR='/app/auto-cert'
SERVER_CERT_DIR='/etc/nginx/certs'
ROOT_CA_NAME="${ROOTCA:=RootCa}"
LOCALHOST_CERT_NAME="${AUTOCERT:=shared}"
DOMAINS_EXT_FILE="${OUT_DIR}/domains.ext"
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
  openssl req -x509 -nodes -new -sha256 -days 3650 -newkey rsa:2048 -keyout "${ROOT_CA_PATH}.key" -out "${ROOT_CA_PATH}.pem" -subj "/C=CZ/CN=Local-Dev-Root-CA" &&
  openssl x509 -outform pem -in "${ROOT_CA_PATH}.pem" -out "${ROOT_CA_PATH}.crt"
}

# Warns in the log (stderr) when the root CA ends within 30 days or has ended.
_check_root_ca() {
  root_line=$(/app/check-root-ca.sh)
  case "$root_line" in
  *"status=expiring "* | *"status=expired "*)
    root_end=${root_line##*not_after=}
    case "$root_line" in
    *"status=expired "*) root_state="has expired on ${root_end}" ;;
    *) root_state="expires on ${root_end}" ;;
    esac
    case "$root_line" in
    *"owner=dev-proxy "*)
      echo "WARNING: the dev-proxy root CA ${ROOT_CA_PATH}.crt ${root_state}." >&2
      echo "To renew it: stop the proxy, delete ${ROOT_CA_NAME}.* in the certs folder, start the proxy, and import the new ${ROOT_CA_NAME}.crt into your browsers and systems." >&2
      ;;
    *)
      echo "WARNING: the root CA ${ROOT_CA_PATH}.crt ${root_state}. It is managed outside dev-proxy: renew it there." >&2
      ;;
    esac
    ;;
  esac
}

# Apple platforms (Safari, iOS) reject TLS server certificates valid for more
# than 825 days, see https://support.apple.com/en-us/103769
SHARED_CERT_DAYS=825

_generate_shared_cert() {
  openssl req -new -nodes -newkey rsa:2048 -keyout "${LOCALHOST_CERT_PATH}.key" -out "${LOCALHOST_CERT_PATH}.csr" -subj "/C=CZ/ST=Stateless/L=GingerbreadCity/O=Localhost-Certificates/CN=localhost.local" || return 1
  openssl x509 -req -sha256 -days "${SHARED_CERT_DAYS}" -in "${LOCALHOST_CERT_PATH}.csr" -CA "${ROOT_CA_PATH}.pem" -CAkey "${ROOT_CA_PATH}.key" -CAcreateserial -extfile "${DOMAINS_EXT_FILE}" -out "${LOCALHOST_CERT_PATH}.crt" || return 1

  # Copy and overwrite certificates to nginx certs dir. Each file goes to a
  # temporary file in the same dir first and then replaces the old file (mv
  # is atomic there): nginx never reads a partly written file, and each new
  # certificate is a new file (inode). nginx (ssl_object_cache_inheritable,
  # on by default since 1.27.4) keeps a certificate from the last reload when
  # the inode and the modification time (in seconds) of its file did not
  # change, so a cp into the old file in the same second is not loaded.
  # Nothing is installed unless every step before succeeded. The pair is
  # replaced key first; when the certificate then cannot be replaced, the old
  # key comes back from a copy (a copy, not a hard link: some bind mounts, for
  # example on Docker Desktop, may not support links), so nginx never gets a
  # new key with an old certificate.
  crt_tmp="${SERVER_CERT_DIR}/${LOCALHOST_CERT_NAME}.crt.tmp"
  key_tmp="${SERVER_CERT_DIR}/${LOCALHOST_CERT_NAME}.key.tmp"
  key_old="${SERVER_CERT_DIR}/${LOCALHOST_CERT_NAME}.key.old"
  key_dst="${SERVER_CERT_DIR}/${LOCALHOST_CERT_NAME}.key"
  crt_dst="${SERVER_CERT_DIR}/${LOCALHOST_CERT_NAME}.crt"
  rm -f "$key_old"
  if cp "${LOCALHOST_CERT_PATH}.crt" "$crt_tmp" &&
     cp "${LOCALHOST_CERT_PATH}.key" "$key_tmp" &&
     { [ ! -e "$key_dst" ] || cp -p "$key_dst" "$key_old"; } &&
     mv -f "$key_tmp" "$key_dst"; then
    if mv -f "$crt_tmp" "$crt_dst"; then
      rm -f "$key_old"
      return 0
    fi
    # The certificate was not replaced: restore the key that belongs to it.
    if [ -e "$key_old" ]; then
      mv -f "$key_old" "$key_dst" ||
        echo "auto-cert.sh: could not restore $key_dst; the key and the certificate do not match" >&2
    else
      rm -f "$key_dst"
    fi
  fi
  rm -f "$crt_tmp" "$key_tmp" "$key_old"
  return 1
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

_init || { echo "auto-cert.sh: cannot create the root certificate" >&2; exit 1; }
_check_root_ca

echo "Regenerating shared certificate"
status=0
if ! _create_domains_ext || ! _generate_shared_cert; then
  echo "auto-cert.sh: cannot create the shared certificate, the old one is kept" >&2
  status=1
fi

rm -f "$DOMAINS_EXT_FILE"
exit "$status"
