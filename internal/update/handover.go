package update

import (
	"os/exec"
	"strings"
	"syscall"
)

// HandoverVar tells a launcher that the script file was just replaced by a
// newer version: it skips its own self-update and does the rest of
// "update" (the contract of the bridge, bash 1.3.0).
const HandoverVar = "DEV_PROXY_HANDOVER"

// HandoverEnv returns a copy of env with DEV_PROXY_HANDOVER=1 (other values
// of it removed).
func HandoverEnv(env []string) []string {
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if strings.HasPrefix(kv, HandoverVar+"=") {
			continue
		}
		out = append(out, kv)
	}
	return append(out, HandoverVar+"=1")
}

// Handover replaces this process with "bash <script> <args...>" (bash from
// PATH, else /bin/bash) and the environment env with DEV_PROXY_HANDOVER=1.
// args are the original arguments, unchanged. It returns only on a failure.
func Handover(script string, args, env []string) error {
	path, argv, envv := handoverCommand(script, args, env, exec.LookPath)
	return syscall.Exec(path, argv, envv)
}

func handoverCommand(script string, args, env []string, lookPath func(string) (string, error)) (string, []string, []string) {
	bash, err := lookPath("bash")
	if err != nil || bash == "" {
		bash = "/bin/bash"
	}
	argv := append([]string{bash, script}, args...)
	return bash, argv, HandoverEnv(env)
}
