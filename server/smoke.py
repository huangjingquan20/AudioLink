"""Run a release smoke test on Linux without root, a domain or a public listener."""
from pathlib import Path
import os
import shutil
import socket
import ssl
import struct
import subprocess
import sys
import tempfile
import time
import urllib.request


def local_address(kind):
    with socket.socket(socket.AF_INET, kind) as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()


def probe_udp(address):
    txid = os.urandom(12)
    cookie = 0x2112A442
    packet = struct.pack("!HHI12s", 1, 0, cookie, txid)
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as udp:
        udp.settimeout(2)
        udp.connect(address)
        udp.send(packet)
        reply = udp.recv(1500)
        assert reply[:2] == b"\x01\x01" and reply[4:20] == packet[4:20]
        attr, size, family, port, addr = struct.unpack("!HHHHI", reply[20:32])
        assert (attr, size, family) == (0x20, 8, 1)
        assert (port ^ (cookie >> 16)) == udp.getsockname()[1]
        assert (addr ^ cookie) == 0x7F000001


def run(release):
    with tempfile.TemporaryDirectory() as work:
        subprocess.run(["tar", "-xzf", release, "-C", work], check=True)
        for script in Path(work, "deploy").glob("*.sh"):
            subprocess.run(["sh", "-n", script], check=True)
        server = Path(work, "audiolink-server")
        server.chmod(0o700)
        if shutil.which("systemd-analyze"):
            units = Path(work, "etc/systemd/system")
            units.mkdir(parents=True)
            installed = Path(work, "usr/local/lib/audiolink/audiolink-server")
            installed.parent.mkdir(parents=True)
            installed.hardlink_to(server)
            unit = units / "audiolink.service"
            shutil.copyfile(Path(work, "deploy/systemd/audiolink.service"), unit)
            unit.chmod(0o644)
            for target in ("sysinit", "shutdown", "basic", "multi-user"):
                (units / f"{target}.target").write_text("[Unit]\nDescription=Test target\n")
            subprocess.run(["systemd-analyze", "verify", f"--root={work}", unit.name], check=True)
        subprocess.run([
            "openssl", "req", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:prime256v1",
            "-x509", "-nodes", "-days", "1", "-subj", "/CN=localhost",
            "-addext", "subjectAltName=IP:127.0.0.1", "-keyout", "key.pem", "-out", "cert.pem",
        ], cwd=work, check=True)
        tcp = local_address(socket.SOCK_STREAM)
        udp = local_address(socket.SOCK_DGRAM)
        process = subprocess.Popen([
            server, "-cert", "cert.pem", "-key", "key.pem",
            "-wss", "%s:%s" % tcp, "-stun", "%s:%s" % udp,
        ], cwd=work)
        try:
            ctx = ssl.create_default_context(cafile=str(Path(work, "cert.pem")))
            opener = urllib.request.build_opener(
                urllib.request.ProxyHandler({}), urllib.request.HTTPSHandler(context=ctx))
            for _ in range(30):
                if process.poll() is not None:
                    raise RuntimeError("Server exited on startup")
                try:
                    with opener.open("https://%s:%s/healthz" % tcp, timeout=2) as resp:
                        assert resp.read() == b"ok\n"
                    break
                except OSError:
                    time.sleep(0.1)
            else:
                raise RuntimeError("TLS health check failed")
            probe_udp(udp)
            print("TLS health and UDP Binding passed on loopback", flush=True)
            subprocess.run(["ps", "-p", str(process.pid), "-o", "pid,rss,comm"], check=True)
        finally:
            process.terminate()
            process.wait(timeout=5)


if __name__ == "__main__":
    run(sys.argv[1])
