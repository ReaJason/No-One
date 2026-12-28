import argparse
import contextlib
import os
import subprocess
import sys
from pathlib import Path


@contextlib.contextmanager
def lab_lock(root):
    path = Path(os.environ.get("NOONE_LAB_LOCK_FILE", root / "lab" / "runtime" / ".test.lock"))
    path.parent.mkdir(parents=True, exist_ok=True)
    with path.open("a+b") as stream:
        if os.name == "nt":
            import msvcrt

            stream.seek(0, os.SEEK_END)
            if stream.tell() == 0:
                stream.write(b"\0")
                stream.flush()
            stream.seek(0)
            msvcrt.locking(stream.fileno(), msvcrt.LK_LOCK, 1)
        else:
            import fcntl

            fcntl.flock(stream.fileno(), fcntl.LOCK_EX)
        try:
            yield
        finally:
            if os.name == "nt":
                stream.seek(0)
                msvcrt.locking(stream.fileno(), msvcrt.LK_UNLCK, 1)
            else:
                fcntl.flock(stream.fileno(), fcntl.LOCK_UN)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--hold", action="store_true")
    parser.add_argument("command", nargs=argparse.REMAINDER)
    args = parser.parse_args()
    root = Path(__file__).resolve().parent.parent
    with lab_lock(root):
        if args.hold:
            print("locked", flush=True)
            sys.stdin.buffer.read()
            return 0
        command = args.command
        if command and command[0] == "--":
            command = command[1:]
        if not command:
            parser.error("a command or --hold is required")
        return subprocess.run(command, check=False, cwd=root).returncode


if __name__ == "__main__":
    sys.exit(main())
