// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// The routes of the durable work commands, as the session's MCP server (sessionmcp.go) sends
// them for an agent and `olivares work apply` sends them for a person. Work items are Engineer
// (EDITIONS K2): the route gate places their writes, so a Community engine refuses them with the
// edition, and the `work` command itself is withheld from the Community build (cmd_work.go). The
// table moved here from cmd_work.go because the session's MCP server, in every edition, reads it.

const workAPIBase = "/v1/m/sessions"

type workCommandRoute struct {
	method          string
	path            func(map[string]any) (string, error)
	requiresVersion bool
}

var workCommandRoutes = map[string]workCommandRoute{
	"item.create":       {method: http.MethodPost, path: workStaticPath("/work-items")},
	"item.update":       workItemRoute(http.MethodPatch, ""),
	"item.ready":        workItemRoute(http.MethodPost, "/transitions"),
	"item.block":        workItemRoute(http.MethodPost, "/transitions"),
	"item.unblock":      workItemRoute(http.MethodPost, "/transitions"),
	"item.submit":       workItemRoute(http.MethodPost, "/transitions"),
	"item.complete":     workItemRoute(http.MethodPost, "/transitions"),
	"item.fail":         workItemRoute(http.MethodPost, "/transitions"),
	"item.cancel":       workItemRoute(http.MethodPost, "/transitions"),
	"item.archive":      workItemRoute(http.MethodPost, "/transitions"),
	"item.assign":       workItemRoute(http.MethodPost, "/assignments"),
	"dependency.add":    workItemRoute(http.MethodPost, "/dependencies"),
	"dependency.remove": {method: http.MethodDelete, path: workDependencyRemovePath, requiresVersion: true},
	"acceptance.add":    workItemRoute(http.MethodPost, "/acceptance"),
	"acceptance.update": {
		method:          http.MethodPatch,
		path:            workAcceptanceEvaluatePath,
		requiresVersion: true,
	},
	"acceptance.evaluate": {
		method:          http.MethodPatch,
		path:            workAcceptanceEvaluatePath,
		requiresVersion: true,
	},
	"decision.set": {
		method:          http.MethodPost,
		path:            workStaticPath("/decisions"),
		requiresVersion: true,
	},
	"decision.supersede": {
		method:          http.MethodPost,
		path:            workStaticPath("/decisions"),
		requiresVersion: true,
	},
	"decision.revoke": {
		method:          http.MethodPost,
		path:            workDecisionRevokePath,
		requiresVersion: true,
	},
	"lease.acquire":      workItemRoute(http.MethodPost, "/lease/acquire"),
	"lease.renew":        workItemRoute(http.MethodPost, "/lease/renew"),
	"lease.release":      workItemRoute(http.MethodPost, "/lease/release"),
	"lease.takeover":     workItemRoute(http.MethodPost, "/lease/takeover"),
	"lease.revoke":       workItemRoute(http.MethodPost, "/lease/revoke"),
	"lease.clock_rebase": workItemRoute(http.MethodPost, "/lease/clock-rebase"),
}

func workStaticPath(path string) func(map[string]any) (string, error) {
	return func(map[string]any) (string, error) { return path, nil }
}

func workItemRoute(method, suffix string) workCommandRoute {
	return workCommandRoute{
		method: method,
		path: func(doc map[string]any) (string, error) {
			id, err := requiredWorkString(doc, "work_item_id")
			if err != nil {
				return "", err
			}
			return "/work-items/" + url.PathEscape(id) + suffix, nil
		},
		requiresVersion: true,
	}
}

func workDependencyRemovePath(doc map[string]any) (string, error) {
	workItemID, err := requiredWorkString(doc, "work_item_id")
	if err != nil {
		return "", err
	}
	dependencyID, err := requiredWorkStringAlias(doc, "target_id", "dependency_id", "dep_id")
	if err != nil {
		return "", err
	}
	return "/work-items/" + url.PathEscape(workItemID) + "/dependencies/" + url.PathEscape(dependencyID), nil
}

func workAcceptanceEvaluatePath(doc map[string]any) (string, error) {
	workItemID, err := requiredWorkString(doc, "work_item_id")
	if err != nil {
		return "", err
	}
	criterionID, err := requiredWorkString(doc, "criterion_id")
	if err != nil {
		return "", err
	}
	return "/work-items/" + url.PathEscape(workItemID) + "/acceptance/" + url.PathEscape(criterionID), nil
}

func workDecisionRevokePath(doc map[string]any) (string, error) {
	decisionID, err := requiredWorkString(doc, "decision_id")
	if err != nil {
		return "", err
	}
	return "/decisions/" + url.PathEscape(decisionID) + "/revoke", nil
}

func requiredWorkString(doc map[string]any, key string) (string, error) {
	value, ok := doc[key].(string)
	value = strings.TrimSpace(value)
	if !ok || value == "" {
		return "", workUsagef("WorkCommand %s is required", key)
	}
	return value, nil
}

func requiredWorkStringAlias(doc map[string]any, keys ...string) (string, error) {
	for _, key := range keys {
		if value, ok := doc[key].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value), nil
		}
	}
	return "", workUsagef("WorkCommand %s is required", strings.Join(keys, " or "))
}

func workUsagef(format string, args ...any) error {
	return exitcode.New(exitcode.Usage, fmt.Errorf(format, args...))
}

func decodeWorkJSON(body []byte, dst any) error {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	return nil
}
