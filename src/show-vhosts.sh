#!/usr/bin/env bash
set -e

RETRY_INTERVAL=2
RETRY_MAX=3

# Prints the server names in the nginx configuration, one per line, without
# localhost and 127.0.0.1. No names is a valid result (zero vhosts), but right
# after the start docker-gen may not have written the configuration yet, so it
# tries again while "nginx -T" fails or finds no names.
# Returns 1 when "nginx -T" failed on the last try.
function get_domains_with_retry() {
	local retry_count=$RETRY_MAX
	local config domains status

	while [ "$retry_count" -gt 0 ]; do
		status=0
		domains=
		if config=$(nginx -T 2>/dev/null); then
			# Retrieve a list of distinct server names from the nginx configuration.
			# Remove localhost from the list, if present.
			domains=$(echo "$config" | sed -nr "s/^\s+server_name\s+([^_ ]+)\s*;/\1/p" | uniq |
				grep -v -E '^(localhost|127\.0\.0\.1)$' || true)
		else
			status=1
		fi

		if [ "$status" -eq 0 ] && [ -n "$domains" ]; then
			break
		fi

		# Decrement retry count and wait before retrying
		retry_count=$((retry_count - 1))
		if [ "$retry_count" -gt 0 ]; then
			sleep $RETRY_INTERVAL
		fi
	done

	if [ "$status" -ne 0 ]; then
		echo "show-vhosts.sh: nginx -T failed: cannot read the nginx configuration" >&2
		return 1
	fi
	if [ -n "$domains" ]; then
		echo "$domains"
	fi
}

# One server name per line. With no names (or when nginx -T fails) it prints
# the message of 1.2.12 on stdout and returns 1: other launchers check it.
function list_domains() {
	local domains

	if ! domains=$(get_domains_with_retry) || [ -z "$domains" ]; then
		echo "No server names found in the nginx configuration."
		return 1
	fi
	echo "$domains"
}

function print() {
	local domains

	if ! domains=$(get_domains_with_retry) || [ -z "$domains" ]; then
		echo "No server names found in the nginx configuration."
		return 1
	fi

	# Process the list of server names.
	# Get the last two parts of each domain name.
	# Sort by the first field.
	echo "$domains" | \
	awk -F'.' '{ print $(NF-1) "." $NF "\t" $0 }' | \
	sort -k1,1 | \
	awk -v PROTOCOL="$PROTOCOL" -v PORT="$PORT" -F'\t' 'BEGIN {
		GREEN="\033[1;32m"
		NC="\033[0m"
	}
	function format(i, link) { # Function to format the output.
		return "\t" i ". " PROTOCOL "://" link PORT "\n";
	}
	{
		if(x!=$1){ # Separation logic between different domains.
			if(x!="") print "\n" y;
			x=$1; y=GREEN $1 NC "\n"; i = 1;
		}
		y = y format(i++, $2); # Append formatted output
	} END{ print y }' # END clause to ensure the last part is also printed out.
}

# A JSON array; "[]" when there are no server names.
function print_json() {
	local domains

	domains=$(get_domains_with_retry) || return 1

	# Process the list of server names and format as JSON [{"name": "example.com", "url": "$PROTOCOL://example.com:$PORT"}]
	echo "$domains" | jq -R -s -c '
		[split("\n")[] | select(length > 0) |
		{
			"name": .,
			"url": "'"$PROTOCOL"'://\(.)'"$PORT"'"
		}] '
}

if [ -n "$HTTPS_PORT" ]; then
	PORT=$(if [ "$HTTPS_PORT" -ne 443 ]; then echo ":$HTTPS_PORT"; else echo ""; fi)
	PROTOCOL="https"
else
	PORT=""
	PROTOCOL="http"
fi

# print the list of server names, if it fails, try again after N seconds (dont output error on first try)
if [ "$1" == "--list" ]; then
	list_domains || exit 1
	exit 0
fi

if [ "$1" == "--json" ]; then
	print_json
	exit 0
fi

print 2>/dev/null || (sleep $RETRY_INTERVAL && print)
