# shellcheck shell=bash
# The vhost page loads Tailwind from the image, not from a CDN, so it has
# styles without internet access.

dp_setup
dp_proxy_up
page=$(dp_curl https localhost /)
assert_not_contains "$page" "cdn.tailwindcss.com" "no CDN"
assert_contains "$page" 'src="/js/tailwind.min.js"' "local Tailwind"
assert_eq 200 "$(dp_status https localhost /js/tailwind.min.js)" "Tailwind file served"
assert_contains "$(dp_curl https localhost /js/tailwind.min.js | head -c 20)" "(()=>{" "Tailwind content"
