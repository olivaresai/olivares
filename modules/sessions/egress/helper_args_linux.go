// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package egress

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/olivaresai/olivares/core/runtime/confine"
)

// decodeHelperSpec reads a network supervisor's specification. strict also refuses a field this
// binary does not know (CheckHelperSpec), where the supervisor reads it as encoding/json does.
func decodeHelperSpec(raw []byte, strict bool) (helperSpec, error) {
	var req helperSpec
	if !strict {
		return req, json.Unmarshal(raw, &req)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return req, err
	}
	if dec.More() {
		return req, errors.New("invalid character after the top-level value")
	}
	return req, nil
}

// decodeContainerSpec reads a container relay's request (containerArg's payload).
func decodeContainerSpec(payload string, strict bool) (helperSpec, error) {
	req, err := decodeHelperSpec([]byte(payload), strict)
	if err == nil && (!req.Container || req.Files != 0 || req.ReadyFD != 3 || len(req.Args) == 0) {
		err = errors.New("not a container relay's request")
	}
	return req, err
}

// CheckHelperArgs reads a network stage's arguments (those after the helper argument) as
// RunHelper reads them, and acts on none; next reads what the exec stage hands on to the
// filesystem helper. The supervisor's specification comes on a descriptor: CheckHelperSpec.
func CheckHelperArgs(args []string, next func([]string) error) error {
	switch {
	case len(args) == 2 && args[0] == containerArg:
		_, err := decodeContainerSpec(args[1], true)
		return err
	case len(args) >= 3 && (args[0] == execArg || args[0] == containerExecArg):
		if fd, err := strconv.Atoi(args[1]); err != nil || fd < 3 {
			return errors.New("the network exec stage names no ready descriptor")
		}
		if args[0] == containerExecArg {
			return nil
		}
		return next(args[2:])
	case len(args) == 2 && args[0] == namespaceArg:
		if fd, err := strconv.Atoi(args[1]); err != nil || fd < 3 {
			return errors.New("the session network helper was not handed its spec")
		}
		return nil
	}
	return errors.New("not a network stage's arguments")
}

// CheckHelperSpec reads a network supervisor's specification, as the engine writes it on the
// descriptor namespaceArg names, strictly, and the filesystem helper's arguments in it as the
// supervisor hands them on (its mount layer taken first, when the session is not a container's).
func CheckHelperSpec(raw []byte, fd int, next func([]string) error) error {
	req, err := decodeHelperSpec(raw, true)
	if err != nil {
		return err
	}
	if fd != specFD(req.Files) || req.ReadyFD != 3+req.Files || req.Files < 0 || req.Files > 128 || len(req.Args) < 3 {
		return errors.New("the session network helper's spec does not match its descriptors")
	}
	if req.Container {
		return nil
	}
	rest, err := confine.CheckMountsLayer(req.Args[2:])
	if err != nil {
		return err
	}
	return next(rest)
}
