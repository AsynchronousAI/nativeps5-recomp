#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-or-later
#
# A fake nps5-pkgfsd for the unit tests (tests/pkgref/pkgref_unit.c, tools/pkgref_stubs.py tests): speaks protocol v1
# (hello, list, open, stat, read, quit) over stdin/stdout and serves deterministic pattern files, no package needed.
# Environment: FAKE_FILES="path:size:seed,..." (the files; a path may hold spaces and UTF-8), FAKE_MAX_READ (default
# 65536), FAKE_PIDFILE (one line "<pid>" appended per start), FAKE_ARGLOG (argv appended), FAKE_LIE=<prefix> (open
# reports size+1 for paths with that prefix), FAKE_ERR=<prefix> (reads of such files answer "err io ..."),
# FAKE_ENDLESS=<prefix> (reads of such files answer ok with more bytes than asked), FAKE_HANG=<prefix> (reads of such files
# never answer), FAKE_DIE=<prefix> (reads of such files answer "ok <n>", half the bytes, then the process exits),
# FAKE_ERR_AFTER=<off> (reads at or after that offset answer "err io"), FAKE_SHUFFLE=1 (file ids differ in every
# process: a client must learn them with open), FAKE_FDCHECK=<fd>:<log> (appends "open"/"closed" for that inherited fd),
# FAKE_MASKLOG=<log> (appends the blocked signal numbers at start).
# pattern(seed, off) = ((off * 2654435761) >> 13 ^ seed ^ (off >> 9)) & 255
import os
import sys


def pattern(seed, a, b):
    return bytes((((i * 2654435761) >> 13) ^ seed ^ (i >> 9)) & 255 for i in range(a, b))


def main():
    files = []
    for item in os.environ.get("FAKE_FILES", "").split(","):
        if item:
            p, s, sd = item.rsplit(":", 2)
            files.append((p, int(s), int(sd)))
    max_read = int(os.environ.get("FAKE_MAX_READ", "65536"))
    if os.environ.get("FAKE_PIDFILE"):
        with open(os.environ["FAKE_PIDFILE"], "a") as f:
            f.write("%d\n" % os.getpid())
    if os.environ.get("FAKE_ARGLOG"):
        with open(os.environ["FAKE_ARGLOG"], "a") as f:
            f.write(" ".join(sys.argv[1:]) + "\n")
    lie = os.environ.get("FAKE_LIE")
    err = os.environ.get("FAKE_ERR")
    endless = os.environ.get("FAKE_ENDLESS")
    hang = os.environ.get("FAKE_HANG")
    die = os.environ.get("FAKE_DIE")
    err_after = int(os.environ.get("FAKE_ERR_AFTER", "-1"))
    base = (os.getpid() % 97 + 1) * 1000 if os.environ.get("FAKE_SHUFFLE") == "1" else 0
    if os.environ.get("FAKE_FDCHECK"):
        fd, log = os.environ["FAKE_FDCHECK"].split(":", 1)
        try:
            os.fstat(int(fd))
            st = "open"
        except OSError:
            st = "closed"
        with open(log, "a") as f:
            f.write(st + "\n")
    if os.environ.get("FAKE_MASKLOG"):
        import signal
        with open(os.environ["FAKE_MASKLOG"], "a") as f:
            f.write(" ".join(str(int(x)) for x in sorted(signal.pthread_sigmask(signal.SIG_BLOCK, []))) + "\n")
    inp, out = sys.stdin.buffer, sys.stdout.buffer

    def say(s):
        out.write(s.encode() + b"\n")
        out.flush()

    while True:
        raw = inp.readline()
        if not raw:
            return 0  # stdin EOF: exit, like the real helper
        line = raw.rstrip(b"\n").decode("utf-8", "replace")
        cmd, _, rest = line.partition(" ")
        if cmd == "hello":
            say("ok proto=1 server=fake/0 max_read=%d max_line=4096" % max_read)
        elif cmd == "list":
            say("ok %d" % len(files))
            for i, (p, s, _) in enumerate(files):
                say("%d %d %s" % (i + base, s, p))
        elif cmd == "open":
            for i, (p, s, _) in enumerate(files):
                if p == rest:
                    say("ok %d %d" % (i + base, s + (1 if lie and p.startswith(lie) else 0)))
                    break
            else:
                say("err not_found no such file")
        elif cmd == "stat":
            say("ok files=%d blocks=0 mount=0 cache_used=0 cache_cap=0 hits=0 misses=0 index=built" % len(files))
        elif cmd == "read":
            try:
                i, off, ln = (int(x) for x in rest.split())
                if i < base:
                    raise IndexError
                p, s, sd = files[i - base]
            except (ValueError, IndexError):
                say("err bad_request read <id> <off> <len>")
                continue
            if ln > max_read or ln > (4 << 20):
                say("err bad_request len too big")
            elif err and p.startswith(err):
                say("err io simulated failure")
            elif err_after >= 0 and off >= err_after:
                say("err io simulated failure at offset")
            elif hang and p.startswith(hang):
                import time
                time.sleep(3600)
            elif die and p.startswith(die):
                n = max(0, min(ln, s - off))
                say("ok %d" % n)
                out.write(pattern(sd, off, off + n // 2))
                out.flush()
                os._exit(9)
            else:
                n = max(0, min(ln, s - off))
                data = pattern(sd, off, off + n)
                if endless and p.startswith(endless):
                    say("ok %d" % (ln + 5))
                    out.write(data)
                    out.flush()
                    continue
                say("ok %d" % n)
                out.write(data)
                out.flush()
        elif cmd == "quit":
            say("ok bye")
            return 0
        else:
            say("err bad_request unknown command")


sys.exit(main())
