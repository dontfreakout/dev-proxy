# shellcheck shell=bash
# Unit tests for src/build/edit-template.sh (run by tests/unit/run.sh).
# shellcheck disable=SC2016 # the texts are literal template text

EDIT_TEMPLATE=$DP_REPO/src/build/edit-template.sh

# Writes a template with the target lines of the nginx-proxy 1.11.8
# template, between filler lines.
_write_template() { # <file>
	cat >"$1" <<'EOF'
# nginx-proxy
{{- block "fallback_server" $globals }}
server {}
{{- end }}
{{- if (exists "/etc/nginx/proxy.conf") }}
include /etc/nginx/proxy.conf;
{{- end }}
        {{- $keepalive := groupByLabel $vpath_containers "com.github.nginx-proxy.nginx-proxy.keepalive" | keys | first | default "auto" }}
    {{- $cert := or $userIdentifiedCert $vhostCert $parentVhostCert $defaultCert }}
    {{- if (exists (printf "/etc/nginx/certs/%s.ca.crt" $vhostFileName)) }}
    {{ else if (exists "/etc/nginx/certs/ca.crt") }}
    {{ end }}
EOF
}

# Removes the lines that contain <text> from <file>.
_remove_line() { # <file> <text>
	grep -vF -- "$2" "$1" >"$1.new"
	mv "$1.new" "$1"
}

test_edits_apply() {
	local file=$UNIT_TMP/nginx.tmpl out content
	_write_template "$file"
	out=$("$EDIT_TEMPLATE" "$file" 2>&1) || fail "edit-template.sh failed: $out"
	content=$(cat "$file")
	assert_contains "$content" 'default "disabled" }}' "keepalive default"
	assert_contains "$content" 'or $globals.Env.AUTOCERT $userIdentifiedCert' "cert precedence"
	assert_contains "$content" '{{ else if false }}' "global client CA"
	assert_not_contains "$content" 'default "auto" }}' "old keepalive default removed"
	assert_not_contains "$content" 'exists "/etc/nginx/certs/ca.crt"' "global ca.crt check removed"
}

test_missing_target_fails() {
	local file=$UNIT_TMP/nginx.tmpl out
	_write_template "$file"
	_remove_line "$file" '{{- $cert :='
	if out=$("$EDIT_TEMPLATE" "$file" 2>&1); then
		fail "exit 0 without the cert line"
	fi
	assert_contains "$out" "cert precedence" "message names the missing edit"
}

test_missing_block_fails() {
	local file=$UNIT_TMP/nginx.tmpl out
	_write_template "$file"
	_remove_line "$file" 'block "fallback_server"'
	if out=$("$EDIT_TEMPLATE" "$file" 2>&1); then
		fail "exit 0 without the fallback_server block"
	fi
	assert_contains "$out" "fallback_server block" "message names the block"
}

test_missing_proxy_conf_hook_fails() {
	local file=$UNIT_TMP/nginx.tmpl out
	_write_template "$file"
	_remove_line "$file" 'include /etc/nginx/proxy.conf;'
	if out=$("$EDIT_TEMPLATE" "$file" 2>&1); then
		fail "exit 0 without the proxy.conf include"
	fi
	assert_contains "$out" "proxy.conf hook" "message names the hook"
}

test_double_apply_fails() {
	local file=$UNIT_TMP/nginx.tmpl out
	_write_template "$file"
	out=$("$EDIT_TEMPLATE" "$file" 2>&1) || fail "first run failed: $out"
	if out=$("$EDIT_TEMPLATE" "$file" 2>&1); then
		fail "second run exit 0 on an edited template"
	fi
	echo "second run: $out"
}
