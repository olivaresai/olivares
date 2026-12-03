// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

package serverhandover

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

// The image helper releases the engine's start after it stages the requested
// port. PID 1 supplies the engine cgroup to the helper and its verdict to the engine.
type ImagePortManager struct {
	conn  *dbus.Conn
	owner string
}

func OpenImagePortManager(ctx context.Context) (*ImagePortManager, error) {
	socket, err := (&net.Dialer{}).DialContext(ctx, "unix", "/run/dbus/system_bus_socket")
	if err != nil {
		return nil, err
	}
	conn, err := dbus.NewConn(socket, dbus.WithContext(ctx))
	if err != nil {
		socket.Close()
		return nil, err
	}
	m := &ImagePortManager{conn: conn}
	if err = conn.Auth(nil); err == nil {
		err = conn.Hello()
	}
	if err == nil {
		err = conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.GetNameOwner", dbus.FlagNoAutoStart, "org.freedesktop.systemd1").Store(&m.owner)
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	return m, nil
}

func (m *ImagePortManager) Close() { m.conn.Close() }

func (m *ImagePortManager) property(ctx context.Context, path dbus.ObjectPath, prop string) (dbus.Variant, error) {
	var v dbus.Variant
	err := m.conn.Object(m.owner, path).CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", dbus.FlagNoAutoStart, "org.freedesktop.systemd1.Service", prop).Store(&v)
	return v, err
}

// EngineControlGroup returns the kernel identity of the engine unit's cgroup.
func (m *ImagePortManager) EngineControlGroup(ctx context.Context) (uint64, error) {
	v, err := m.property(ctx, "/org/freedesktop/systemd1/unit/olivares_2eservice", "ControlGroupId")
	if err != nil {
		return 0, err
	}
	group, ok := v.Value().(uint64)
	if !ok {
		return 0, errors.New("invalid engine control group")
	}
	return group, nil
}

// CheckImagePortInvocation rejects a stage left behind by an earlier helper.
func (m *ImagePortManager) CheckImagePortInvocation(ctx context.Context, operation string) error {
	var v dbus.Variant
	err := m.conn.Object(m.owner, "/org/freedesktop/systemd1/unit/olivares_2dconsole_2dport_2eservice").CallWithContext(ctx,
		"org.freedesktop.DBus.Properties.Get", dbus.FlagNoAutoStart, "org.freedesktop.systemd1.Unit", "InvocationID").Store(&v)
	if err != nil {
		return err
	}
	id, ok := v.Value().([]byte)
	if !ok || len(id) != 16 || hex.EncodeToString(id) != operation {
		return errors.New("console port approval belongs to an earlier start")
	}
	return nil
}

// WaitForImagePort follows PID 1 across a helper restart. Its successor
// recovers a durable transaction before announcing the effective port.
func (m *ImagePortManager) WaitForImagePort(ctx context.Context, target, previous int) error {
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	for {
		v, err := m.property(ctx, "/org/freedesktop/systemd1/unit/olivares_2dconsole_2dport_2eservice", "StatusText")
		if err != nil {
			return err
		}
		value, ok := v.Value().(string)
		if !ok {
			return errors.New("invalid console port helper status")
		}
		operation, _, _ := strings.Cut(value, " ")
		if len(operation) == 32 && m.CheckImagePortInvocation(ctx, operation) == nil {
			if final, err := effectivePortVerdict(value, target, previous); final {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// Only a completed commit or rollback is a verdict. Its port is the one
// reported by the helper after writing its applied record and tty1 banner.
func effectivePortVerdict(status string, target, previous int) (bool, error) {
	fields := strings.Fields(status)
	if len(fields) < 3 {
		return false, nil
	}
	port, err := strconv.Atoi(fields[1])
	if err != nil {
		return false, nil
	}
	if len(fields) == 3 && fields[2] == "committed" {
		switch port {
		case target:
			return true, nil
		case previous:
			return true, fmt.Errorf("the console port helper kept port %d after restart", previous)
		}
	}
	if len(fields) == 4 && fields[2] == "refused" && port == previous {
		reason, err := base64.RawStdEncoding.DecodeString(fields[3])
		if err != nil || len(reason) == 0 {
			return true, errors.New("the image refused the console port change")
		}
		return true, errors.New(string(reason))
	}
	return false, nil
}
