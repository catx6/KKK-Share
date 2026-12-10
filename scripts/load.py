#!/usr/bin/env python3
"""Exercise streaming with deterministic benign text files. Remove transfers after each run."""
import argparse
import concurrent.futures
import hashlib
import http.client
import json
import os
import secrets
import tempfile
import threading
import time
from urllib.parse import urlsplit


def run(origin, source, expected, size):
    parts = urlsplit(origin)
    connection_type = http.client.HTTPSConnection if parts.scheme == "https" else http.client.HTTPConnection
    started = time.monotonic()

    def request(method, route, payload=None, headers=None, download=False):
        header = {"Origin": origin, **(headers or {})}
        if isinstance(payload, dict):
            header["Content-Type"] = "application/json"
            payload = json.dumps(payload)
        connection = connection_type(parts.hostname, parts.port, timeout=120)
        try:
            connection.request(method, route, body=payload, headers=header)
            response = connection.getresponse()
            if response.status >= 300:
                raise RuntimeError(f"{method} {route.split('/')[1]}: {response.status} {response.read(256)!r}")
            if download:
                digest = hashlib.sha256()
                while data := response.read(64 * 1024):
                    digest.update(data)
                return digest.hexdigest()
            message = response.read()
            return response.getheader("Set-Cookie"), json.loads(message) if message else {}
        finally:
            connection.close()

    _, owner = request("POST", "/api/transfers", {
        "nickname": "bench_" + secrets.token_hex(5), "kind": "file",
        "name": "sample.txt", "size": size, "minutes": 15,
    })
    transfer = owner["id"]
    authorization = {"Authorization": "Bearer " + owner["owner"]}
    try:
        with open(source, "rb") as handle:
            _, result = request("PUT", f"/api/transfers/{transfer}/content", handle, {
                **authorization, "Content-Length": str(size), "Content-Type": "application/octet-stream",
            })
        sent = time.monotonic()
        cookie, _ = request("POST", "/api/receive", {"link": result["link"]})
        digest = request("GET", f"/api/download/{transfer}", headers={"Cookie": cookie.split(";")[0]}, download=True)
        if digest != expected:
            raise RuntimeError("Downloaded bytes differ from the upload")
        ended = time.monotonic()
        return {"upload_and_scan_s": round(sent-started, 3), "receive_s": round(ended-sent, 3)}
    finally:
        request("DELETE", f"/api/transfers/{transfer}", headers=authorization)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--origin", default="http://localhost:8080")
    parser.add_argument("--mib", type=int, default=100, choices=range(1, 101))
    parser.add_argument("--parallel", type=int, default=2, choices=range(1, 7))
    parser.add_argument("--rss-pid", type=int)
    args = parser.parse_args()
    size = args.mib * 1024 * 1024
    digest = hashlib.sha256()
    block = (b"KKK Share college streaming fixture 1234567890\n" * 2048)[:65536]
    stop = threading.Event()
    rss = []

    def memory():
        with open(f"/proc/{args.rss_pid}/status", encoding="ascii") as status:
            for field in status:
                if field.startswith("VmRSS:"):
                    return int(field.split()[1])
        return 0

    def observe():
        while not stop.wait(0.05):
            rss.append(memory())

    with tempfile.TemporaryDirectory() as temp:
        fixture = os.path.join(temp, "sample.txt")
        with open(fixture, "wb") as file:
            left = size
            while left:
                chunk = block[:left]
                file.write(chunk)
                digest.update(chunk)
                left -= len(chunk)
        monitor = None
        if args.rss_pid:
            rss.append(memory())
            monitor = threading.Thread(target=observe, daemon=True)
            monitor.start()
        try:
            with concurrent.futures.ThreadPoolExecutor(args.parallel) as workers:
                metrics = [workers.submit(run, args.origin.rstrip("/"), fixture, digest.hexdigest(), size)
                           for _ in range(args.parallel)]
                results = [task.result() for task in metrics]
        finally:
            stop.set()
            if monitor:
                monitor.join()
        print(json.dumps({"mib_per_file": args.mib, "parallel": args.parallel, "transfers": results,
                          "rss_start_kib": rss[0] if rss else None, "rss_peak_kib": max(rss) if rss else None}))


if __name__ == "__main__":
    main()
