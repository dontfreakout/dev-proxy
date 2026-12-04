#!/bin/bash
# Applies dev-proxy's one-line edits to the upstream nginx-proxy template.
#
#   edit-template.sh <template-path>
#
# Runs at image build time. Each edit is a fixed-string replacement: its target
# must occur exactly once before the edit, and its new text exactly once after.
# The template must also contain the fallback_server block exactly once, because
# /app/dev-proxy.tmpl overrides it, and the proxy.conf include hook exactly once. Any miss exits non-zero with a message that
# names the edit, so an upstream change breaks the build instead of the image.
# shellcheck disable=SC2016 # the edit texts are literal template text
set -eu

template=${1:?usage: edit-template.sh <template-path>}
[ -f "$template" ] || {
	echo "edit-template.sh: no file $template" >&2
	exit 1
}

# Prints how many times <text> occurs in the template.
count() { # <text>
	TEXT=$1 perl -0777 -ne 'my $n = () = /\Q$ENV{TEXT}\E/g; print $n' "$template"
}

expect_once() { # <name> <text> <where>
	local n
	n=$(count "$2")
	if [ "$n" != 1 ]; then
		echo "edit-template.sh: $1: found $n times $3, expected once: $2" >&2
		exit 1
	fi
}

# Checks all targets first, so that a miss leaves the file unchanged.
check() { # <name> <before> <after>
	expect_once "$1" "$2" "before the edit"
}

apply() { # <name> <before> <after>
	BEFORE=$2 AFTER=$3 perl -0777 -pi -e 's/\Q$ENV{BEFORE}\E/$ENV{AFTER}/' "$template"
	expect_once "$1" "$3" "after the edit"
}

edits() { # <function>: calls <function> <name> <before> <after> for each edit
	# AUTOCERT (the shared cert) wins over CERT_NAME and the host certs.
	"$1" "cert precedence" \
		'{{- $cert := or $userIdentifiedCert $vhostCert $parentVhostCert $defaultCert }}' \
		'{{- $cert := or $globals.Env.AUTOCERT $userIdentifiedCert $vhostCert $parentVhostCert $defaultCert }}'
	# No upstream keepalive unless a container asks for it (1.2.2 had none).
	"$1" "keepalive default" \
		'"com.github.nginx-proxy.nginx-proxy.keepalive" | keys | first | default "auto" }}' \
		'"com.github.nginx-proxy.nginx-proxy.keepalive" | keys | first | default "disabled" }}'
	# No client certificate check for every vhost when certs/ca.crt exists.
	"$1" "global client CA" \
		'{{ else if (exists "/etc/nginx/certs/ca.crt") }}' \
		'{{ else if false }}'
}

expect_once "fallback_server block" '{{- block "fallback_server" $globals }}' "in the template"
# /etc/nginx/proxy.conf restores the 1.2.2 headers: the upstream hook must stay.
expect_once "proxy.conf hook" '{{- if (exists "/etc/nginx/proxy.conf") }}' "in the template"
expect_once "proxy.conf hook" 'include /etc/nginx/proxy.conf;' "in the template"
edits check
edits apply
