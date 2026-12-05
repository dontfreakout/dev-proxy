package proxy

import "strings"

// rootCAWarning returns the warning lines for the output line of the
// image's /app/check-root-ca.sh, with the texts of bash 1.3.0. It returns
// nothing unless the root expires within 30 days or has expired. The line
// looks like:
//
//	status=expiring owner=dev-proxy name=RootCa not_after=Dec  9 12:00:00 2026 GMT
//
// name (the ROOTCA of the container) is missing in older images: then the
// root is RootCa.
func rootCAWarning(line, certsDir, script string) []string {
	var state string
	switch {
	case strings.Contains(line, "status=expired "):
		state = "has expired on " + afterLast(line, "not_after=")
	case strings.Contains(line, "status=expiring "):
		state = "expires on " + afterLast(line, "not_after=")
	default:
		return nil
	}
	name := "RootCa"
	if _, rest, ok := strings.Cut(line, " name="); ok {
		name, _, _ = strings.Cut(rest, " ")
	}
	crt := certsDir + "/" + name + ".crt"
	if strings.Contains(line, "owner=dev-proxy ") {
		return []string{
			"WARNING: the dev-proxy root CA " + crt + " " + state + ".",
			"To renew it: stop the proxy (" + script + " stop), delete " + name + ".* in " + certsDir +
				", start the proxy (" + script + "), and import the new " + name + ".crt into your browsers and systems.",
		}
	}
	return []string{
		"WARNING: the root CA " + crt + " " + state + ". It is managed outside dev-proxy: renew it there.",
	}
}

// afterLast returns the text after the last sep, or s when it has no sep
// (like ${s##*sep} in bash).
func afterLast(s, sep string) string {
	if i := strings.LastIndex(s, sep); i >= 0 {
		return s[i+len(sep):]
	}
	return s
}
