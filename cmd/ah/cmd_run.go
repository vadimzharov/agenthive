package main

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"time"
)

func cmdRun(c *apiClient, args []string, _ bool) int {
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprintln(os.Stdout, "usage: ah run ended <id> [--check]\n\nReport that a task run has ended.")
		return 0
	}
	if len(args) < 2 || args[0] != "ended" {
		return fail(fmt.Errorf("usage: ah run ended <id> [--check]"), 2)
	}
	if len(args) == 3 && args[1] == "--check" && args[2] == "" {
		return 0
	}
	if len(args) == 2 && args[1] == "--check" {
		return 0
	}
	if len(args) != 2 || args[1] == "" || args[1][0] == '-' {
		return fail(fmt.Errorf("usage: ah run ended <id> [--check]"), 2)
	}
	path := "/api/agent/runs/" + url.PathEscape(args[1]) + "/ended"
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		_, status, err := c.doWithTimeout(http.MethodPost, path, nil, 3*time.Second)
		if err == nil && status >= 200 && status < 300 {
			return 0
		}
		if err == nil {
			if status < 500 {
				return fail(fmt.Errorf("%d %s", status, http.StatusText(status)), 1)
			}
			lastErr = fmt.Errorf("%d %s", status, http.StatusText(status))
		} else {
			lastErr = err
		}
		if attempt < 2 {
			time.Sleep(200 * time.Millisecond)
		}
	}
	return fail(lastErr, 1)
}
