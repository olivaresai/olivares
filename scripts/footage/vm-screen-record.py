#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Record a QEMU guest's screen, from the first boot screen to the console login, as video.

    vm-screen-record.py --qmp SOCKET --journey J1 --step 1 --edition business --footage DIR
                        [--fps 10] [--until-serial LOG --until-regex 'login:'] [--stop-file F]
                        [--max-seconds 3600] [--no-encode] [--dry-run]

Runs on the lab host beside QEMU, which is started with `-vga std -qmp unix:SOCKET,server=on,wait=off`
(the appliance tests' own boot line; `-display none` is fine, the frames come from the guest's
framebuffer, not from a window). Each tick asks QMP for a `screendump` (PNG when QEMU offers it,
PPM otherwise); a frame equal to the one before it is not kept, it only lengthens that frame, so a
text console that waits ten minutes costs one file. The take ends when the serial log matches
--until-regex (three more seconds are kept so the login prompt is seen), when --stop-file appears,
on SIGINT or after --max-seconds.

The frames are then joined with their measured durations into a 30 fps video on a 3840x2160
canvas: each guest mode is enlarged by the largest whole factor that fits, with nearest-neighbour
pixels (1280x720 becomes exactly 3840x2160, 1024x768 is enlarged twice and centered), lossless
x264 in RGB. The guest's own modes are listed in the take sidecar. Needs ffmpeg for the encoding;
finish.sh then checks the video and adds it to the manifest (--no-encode stops before both).
"""
import argparse
import hashlib
import json
import os
import re
import shutil
import signal
import socket
import struct
import subprocess
import sys
import time

CANVAS = (3840, 2160)
OUT_FPS = 30
SCALE = ("scale=w='iw*floor(min({w}/iw,{h}/ih))':h='ih*floor(min({w}/iw,{h}/ih))':flags=neighbor,"
         "pad={w}:{h}:(ow-iw)/2:(oh-ih)/2:black,format=bgr0").format(w=CANVAS[0], h=CANVAS[1])


class QMP:
    def __init__(self, path):
        self.sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.sock.settimeout(30)
        self.sock.connect(path)
        self.buf = b""
        self.read()  # greeting
        self.call("qmp_capabilities")

    def read(self):
        while True:
            while b"\n" in self.buf:
                line, self.buf = self.buf.split(b"\n", 1)
                if line.strip():
                    msg = json.loads(line)
                    if "event" not in msg:
                        return msg
            chunk = self.sock.recv(65536)
            if not chunk:
                raise ConnectionError("QMP closed")
            self.buf += chunk

    def call(self, command, **arguments):
        self.sock.sendall(json.dumps({"execute": command, "arguments": arguments}).encode() + b"\n")
        return self.read()


def image_size(path):
    with open(path, "rb") as f:
        head = f.read(64)
    if head[:8] == b"\x89PNG\r\n\x1a\n":
        return struct.unpack(">II", head[16:24])
    m = re.match(rb"P6\s+(?:#[^\n]*\n\s*)*(\d+)\s+(\d+)", head)
    if m:
        return int(m.group(1)), int(m.group(2))
    raise ValueError("%s is neither PNG nor PPM" % path)


def grab(args, frames_dir):
    """Frames as [(file, seconds shown)], the guest modes seen and the start/end stamps."""
    os.makedirs(frames_dir, exist_ok=True)
    qmp = QMP(args.qmp)
    fmt = "png"
    stop = {"now": False}
    signal.signal(signal.SIGINT, lambda *_: stop.update(now=True))
    pattern = re.compile(args.until_regex) if args.until_serial else None
    frames, modes, last_digest = [], set(), None
    t0 = time.time()
    started = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(t0))
    deadline, linger = t0 + args.max_seconds, None
    tick = 1.0 / args.fps
    n = 0
    while not stop["now"] and time.time() < deadline and (linger is None or time.time() < linger):
        t = time.time()
        path = os.path.join(frames_dir, "f%07d.%s" % (n, "png" if fmt == "png" else "ppm"))
        reply = qmp.call("screendump", filename=path, **({"format": "png"} if fmt == "png" else {}))
        if "error" in reply and fmt == "png":
            fmt = "ppm"  # QEMU older than 7.1 has no format argument
            continue
        if "error" in reply:
            raise RuntimeError("screendump: %s" % reply["error"].get("desc", "error"))
        with open(path, "rb") as f:
            digest = hashlib.sha256(f.read()).digest()
        if digest == last_digest:
            os.remove(path)
        else:
            modes.add("%dx%d" % image_size(path))
            frames.append([path, t])
            last_digest = digest
            n += 1
        if pattern and linger is None and os.path.exists(args.until_serial):
            with open(args.until_serial, "rb") as f:
                if pattern.search(f.read().decode("utf-8", "replace")):
                    linger = time.time() + 3
        if args.stop_file and os.path.exists(args.stop_file):
            break
        time.sleep(max(0.0, tick - (time.time() - t)))
    t_end = time.time()
    shown = [(p, (frames[i + 1][1] if i + 1 < len(frames) else t_end) - t) for i, (p, t) in enumerate(frames)]
    return shown, sorted(modes), started, time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(t_end))


def encode_argv(listing, out):
    return ["ffmpeg", "-hide_banner", "-loglevel", "error", "-nostdin", "-y", "-f", "concat", "-safe", "0",
            "-i", listing, "-vf", SCALE, "-r", str(OUT_FPS), "-fps_mode", "cfr",
            "-c:v", "libx264rgb", "-preset", "slow", "-qp", "0", out]


def write_listing(shown, listing):
    with open(listing, "w", encoding="utf-8") as f:
        for path, seconds in shown:
            f.write("file '%s'\nduration %.3f\n" % (path.replace("'", "'\\''"), max(seconds, 1.0 / OUT_FPS)))
        if shown:
            f.write("file '%s'\n" % shown[-1][0].replace("'", "'\\''"))  # concat needs the last frame twice


def main(argv):
    ap = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    for name in ("qmp", "journey", "step", "edition", "footage"):
        ap.add_argument("--" + name, required=True)
    ap.add_argument("--fps", type=float, default=10.0)
    ap.add_argument("--until-serial")
    ap.add_argument("--until-regex", default=r"login:\s*$")
    ap.add_argument("--stop-file")
    ap.add_argument("--max-seconds", type=float, default=3600)
    ap.add_argument("--no-encode", action="store_true")
    ap.add_argument("--dry-run", action="store_true")
    args = ap.parse_args(argv)
    for key in ("journey", "step", "edition"):  # they become a path: plain names only
        if not re.match(r"^[A-Za-z0-9][A-Za-z0-9._-]{0,31}$", getattr(args, key)):
            print("vm-screen-record: --%s must be a plain name" % key, file=sys.stderr)
            return 2
    name = "%s-s%s-server-%s-%s" % (args.journey, args.step, args.edition, time.strftime("%Y%m%dT%H%M%SZ", time.gmtime()))
    raw = os.path.join(args.footage, "raw", args.journey)
    frames_dir = os.path.join(args.footage, "tmp", name + "-frames")
    out = os.path.join(raw, name + ".mkv")
    listing = frames_dir + ".txt"
    if args.dry_run:
        print(json.dumps({"qmp": args.qmp, "fps": args.fps, "frames": frames_dir, "output": out,
                          "until": [args.until_serial, args.until_regex], "max_seconds": args.max_seconds,
                          "encode": encode_argv(listing, out)}, indent=1))
        return 0
    for var in ("OLV_RC_DEV_SHA", "OLV_RC_ENTERPRISE_SHA", "FOOTAGE_DENY_PRIVATE", "FOOTAGE_VALUES"):
        if not os.environ.get(var):
            print("vm-screen-record: %s is not set" % var, file=sys.stderr)
            return 2
    shown, modes, started, ended = grab(args, frames_dir)
    if not shown:
        print("vm-screen-record: no frame was captured", file=sys.stderr)
        return 1
    take = {"journey": args.journey, "step": args.step, "surface": "server", "edition": args.edition, "theme": None,
            "recorder": "vm-screen-record.py (QMP screendump)",
            "rc": {"dev": os.environ["OLV_RC_DEV_SHA"], "enterprise": os.environ["OLV_RC_ENTERPRISE_SHA"]},
            "started_at": started, "ended_at": ended, "resolution": "%dx%d" % CANVAS, "unit": "px", "fps": OUT_FPS,
            "measured": {"guest_modes": modes, "distinct_frames": len(shown), "grab_fps": args.fps}}
    write_listing(shown, listing)
    if args.no_encode:
        print("vm-screen-record: %d frames in %s, listing %s" % (len(shown), frames_dir, listing))
        return 0
    os.makedirs(raw, exist_ok=True)
    enc = subprocess.run(encode_argv(listing, out))
    if enc.returncode != 0 or not os.path.exists(out):
        print("vm-screen-record: ffmpeg rc %d; the frames stay in %s" % (enc.returncode, frames_dir), file=sys.stderr)
        return 1
    with open(out + ".take.json", "w", encoding="utf-8") as f:
        json.dump(take, f, indent=1)
    shutil.rmtree(frames_dir)
    os.remove(listing)
    print("vm-screen-record: %s (%d distinct frames, guest modes %s)" % (out, len(shown), ", ".join(modes)))
    return subprocess.run(["bash", os.path.join(os.path.dirname(os.path.abspath(__file__)), "finish.sh"), out, args.footage]).returncode


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
