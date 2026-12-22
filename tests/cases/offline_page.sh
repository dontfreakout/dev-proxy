# shellcheck shell=bash
# The vhost page works without internet access: it loads its styles and scripts
# from the image, never from another host.

dp_setup
dp_proxy_up
page=$(dp_curl https localhost /)
assets=$(printf '%s' "$page" | grep -oE '(src|href)="[^"]+\.(js|css)"' | cut -d '"' -f 2)
assert_eq "$(printf '%s\n' /css/page.css /js/hosts.js /js/page.js)" "$assets" "files that the page loads"
for path in $assets; do
	case "$path" in
	*.css) type=text/css ;;
	*) type=application/javascript ;;
	esac
	assert_eq "200 $type" "$(dp_curl https localhost "$path" -o /dev/null -w '%{http_code} %{content_type}')" "$path is served"
	assert_eq "" "$(dp_curl https localhost "$path" | grep -nE '(https?:)?//[a-z0-9.-]+\.[a-z]+/|@import|url\(' | grep -vF 'http://www.w3.org/2000/svg')" \
		"$path loads nothing from another host"
done
assert_eq "" "$(printf '%s' "$page" | grep -nE '(src|href|action)="(https?:)?//')" "the page has no address of another host"
