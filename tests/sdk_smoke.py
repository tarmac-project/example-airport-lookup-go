"""Exercise compiled guests on a private Docker network with no host ports."""

import csv
import hashlib
import json
import secrets
import shutil
import subprocess
import sys
import tempfile
import time
from contextlib import ExitStack
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
MYSQL = "mysql@sha256:c11782aa2a96624c1efc121768641d96954faa136d6aa82751b032d8c426ffbc"
REDIS = "redis@sha256:7b6fb55d8b0adcd77269dc52b3cfffe5f59ca5d43dec3c90dbe18aacce7942e1"
TOOLS = "golang@sha256:87a41d2539e5671777734e91f467499ed5eafb1fb1f77221dff2744db7a51775"


def docker(*args, quiet=False):
    return subprocess.check_output(["docker", *args], text=True, timeout=360,
                                   stderr=subprocess.PIPE if quiet else None).strip()


def check(actual, expected):
    if actual != expected:
        raise RuntimeError(f"expected {expected!r}, got {actual!r}")


REVISION = "94e1aa5ecf4c882269de48952bcabd4f00deee78"
DIGEST = "8de02b2b84e2188775173fc6b12e6efcc0a9f0266101df4171c5a2078d452f96"


def fixture(directory):
    # Serve the original fetch URL inside Docker without modifying the guest.
    host = "raw.githubusercontent.com"
    web = directory / "www/davidmegginson/ourairports-data" / REVISION
    web.mkdir(parents=True)
    shutil.copy(ROOT / "tests/fixtures/airports.csv", web)
    subprocess.run([
        "openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes",
        "-keyout", "key.pem", "-out", "cert.pem", "-days", "1",
        "-subj", f"/CN={host}", "-addext", f"subjectAltName=DNS:{host}",
    ], cwd=directory, check=True, stderr=subprocess.PIPE)
    config = json.loads((ROOT / "config/tarmac-monolith.json").read_text())
    service = config["services"]["airport-lookup"]
    service["routes"] = [r for r in service["routes"] if r["type"] != "scheduled_task"]
    for name in ("fetch", "load"):
        service["functions"][name] = dict(filepath=f"/functions/data/{name}.wasm", pool_size=1)
        service["routes"].append(dict(type="function", function=name))
    service["routes"].append(dict(type="http", path="/load", methods=["POST"], function="load"))
    (directory / "fixture.json").write_text(json.dumps(config))
    return host


def verify_snapshot(csv_path, sql):
    # Compute the expected last-write-wins rows independently of the Go parser.
    symbols = {"small_airport": "🛩️", "large_airport": "✈️", "medium_airport": "✈️",
               "heliport": "🚁", "seaplane_base": "⚓", "balloonport": "🎈"}
    expected = {}
    accepted = 0
    with csv_path.open(encoding="utf-8", newline="") as stream:
        for count, row in enumerate(csv.DictReader(stream), 1):
            code = row["local_code"]
            if not code:
                continue
            accepted += 1
            country = row["iso_country"]
            flag = "".join(chr(ord(c) - ord("A") + 0x1F1E6) for c in country)
            expected[code] = [row["name"], row["type"], symbols[row["type"]], row["continent"],
                              country, row["iso_region"], row["municipality"], flag, "open"]
    check((count, accepted, len(expected)), (86592, 36213, 34717))
    rows = sql("SELECT JSON_ARRAY(local_code,name,type,type_emoji,continent,iso_country,"
               "iso_region,municipality,emoji,status) FROM airports")
    check(len(rows.splitlines()), len(expected))
    for line in rows.splitlines():
        code, *values = json.loads(line)
        if values != expected.pop(code):
            raise RuntimeError(f"unexpected row for {code}: {values}")
    check(len(expected), 0)
    print(f"{count} CSV rows, {accepted} upserts, 34717 complete database rows verified", flush=True)


def smoke(runtime, directory, mode, snapshot):
    network = "airport-" + secrets.token_hex(8)
    with ExitStack() as cleanup:
        network_id = docker("network", "create", "--internal", network)
        cleanup.callback(docker, "network", "rm", network_id)

        def start(alias, *args):
            cid = docker("run", "-d", "--network", network, "--network-alias", alias, *args)
            cleanup.callback(docker, "rm", "-fv", cid)
            return cid

        mysql = start("mysql", "--tmpfs", "/var/lib/mysql", "--tmpfs", "/var/run/mysqld",
                      "--tmpfs", "/tmp", "-e", "MYSQL_ROOT_PASSWORD=example",
                      "-e", "MYSQL_DATABASE=example", MYSQL)
        redis = start("redis", "--tmpfs", "/data", REDIS)

        def sql(query, quiet=False):
            return docker("exec", "-e", "MYSQL_PWD=example", mysql, "mysql", "-h127.0.0.1",
                          "-uroot", "--default-character-set=utf8mb4", "--raw", "-Nse", query, "example", quiet=quiet)

        def kv(*args):
            return docker("exec", redis, "redis-cli", *args)

        for _ in range(60):
            try:
                if sql("SELECT 1", quiet=True) == "1" and kv("ping") == "PONG":
                    break
            except subprocess.CalledProcessError:
                pass
            time.sleep(1)
        else:
            print(docker("logs", mysql), docker("logs", redis))
            raise RuntimeError("MySQL or Redis did not start")

        extra = []
        if mode == "fixture":
            start(fixture(directory), "-v", f"{directory}:/fixture:ro", "-w", "/fixture/www",
                  TOOLS, "openssl", "s_server", "-accept", "443", "-key", "/fixture/key.pem",
                  "-cert", "/fixture/cert.pem", "-WWW", "-quiet")
            extra = ["-v", f"{directory}/cert.pem:/cert:ro", "-e", "SSL_CERT_FILE=/cert",
                     "-v", f"{directory}/fixture.json:/fixture.json:ro"]

        def server(name):
            config = "/fixture.json" if name == "fixture" else f"/config/tarmac-{name}.json"
            cid = start(name, "-v", f"{runtime}:/tarmac:ro", "-v", f"{ROOT}/config:/config:ro",
                        "-v", f"{ROOT}/functions/build:/functions:ro", *extra,
                        "-e", "APP_HTTP_CLIENT_MAX_RESPONSE_BODY_SIZE=16777216",
                        "-e", "APP_ENABLE_TLS=false", "-e", "APP_LISTEN_ADDR=0.0.0.0:8080",
                        "-e", f"APP_WASM_FUNCTION_CONFIG={config}", "-e", "APP_ENABLE_SQL=true",
                        "-e", "APP_SQL_TYPE=mysql", "-e", "APP_SQL_DSN=root:example@tcp(mysql:3306)/example?readTimeout=1s&writeTimeout=1s&timeout=1s",
                        "-e", "APP_ENABLE_KVSTORE=true", "-e", "APP_KVSTORE_TYPE=redis",
                        "-e", "APP_REDIS_READ_TIMEOUT=1", "-e", "APP_REDIS_WRITE_TIMEOUT=1",
                        "-e", "APP_REDIS_SERVER=redis:6379", TOOLS, "/tarmac")
            try:
                docker("exec", cid, "curl", "-fs", "--retry", "8", "--retry-delay", "1",
                       "--retry-connrefused", "--max-time", "5", "localhost:8080/ready")
            except subprocess.CalledProcessError:
                print(docker("logs", cid))
                raise
            return cid

        if mode == "split":
            server("data-manager")
            app = server("lookup")
        else:
            app = server(mode)

        def post(body, path="/"):
            return json.loads(docker("exec", app, "curl", "-fsS", "--max-time", "300",
                                     "-d", body, "localhost:8080" + path))

        check(sql("SELECT COUNT(*) FROM airports"), "20")
        check(kv("exists", "PHX"), "0")
        phx = '{"local_code":"PHX"}'
        mixed = '{"local_code":"pHx"}'
        first = post(mixed)
        check(kv("exists", "pHx"), "0")
        check(first["ok"], True)
        check(first["source"], "sql")
        check(first["airport"]["local_code"], "PHX")
        check(first["airport"]["name"], "Phoenix Sky Harbor International Airport")
        check(json.loads(kv("get", "PHX")), first["airport"])
        check(post(phx), dict(first, source="cache"))
        check(post("{"), dict(ok=False, stage="validation", local_code="", error="local_code is required"))
        check(post('{"local_code":"ZZZZ"}'), dict(ok=False, stage="sql_query",
                                                  local_code="ZZZZ", error="airport not found"))
        check(kv("exists", "ZZZZ"), "0")
        if mode == "split":
            # Pause only this run's dependencies. Client deadlines bound stalled reads.
            def lookup(code):
                return post(json.dumps({"local_code": code}))

            def recover(code):
                result = lookup(code)
                check(result["source"], "sql")
                check(result["airport"]["local_code"], code)
                check(lookup(code), dict(result, source="cache"))

            docker("pause", redis)
            try:
                check(lookup("PHX"), first)
                check(lookup("ATL")["source"], "sql")
            finally:
                docker("unpause", redis)
            check(kv("ping"), "PONG")
            recover("ORD")

            docker("pause", mysql)
            try:
                check(lookup("PHX"), dict(first, source="cache"))
                failed = lookup("SEA")
                check(failed["ok"], False)
                check(failed["stage"], "sql_query")
                if not failed["error"] or failed["error"] == "airport not found":
                    raise RuntimeError(f"database outage reported as a miss: {failed}")
                check(kv("exists", "SEA"), "0")
            finally:
                docker("unpause", mysql)
            check(sql("SELECT 1"), "1")
            recover("SEA")
            print("Redis and MySQL outages and recovery passed", flush=True)
        if mode == "fixture":
            # A valid CSV prefix must fail before any row is written.
            check(docker("exec", app, "curl", "-sS", "--max-time", "15", "-o", "/dev/null",
                         "-w", "%{http_code}", "-d", "", "localhost:8080/load"), "500")
            logs = docker("logs", app)
            if "airport CSV does not match the pinned snapshot" not in logs:
                raise RuntimeError("short file failed for an unexpected reason: " + logs[-1500:])
            check(sql("SELECT COUNT(*) FROM airports"), "20")
            target = directory / "www/davidmegginson/ourairports-data" / REVISION / "airports.csv"
            shutil.copyfile(snapshot, target)
            started = time.monotonic()
            try:
                summary = post("", "/load")
            except subprocess.CalledProcessError:
                print(docker("logs", "--tail", "20", app))
                raise
            print(summary, round(time.monotonic() - started, 2), "seconds", flush=True)
            check(summary, dict(fetched_bytes=snapshot.stat().st_size, parsed_airports=36213,
                                successful_upsert=36213, failed_upsert=0))
            verify_snapshot(snapshot, sql)
            check(kv("exists", "PHX"), "0")
            refreshed = post(mixed)
            check(refreshed["source"], "sql")
            check(refreshed["airport"]["type_emoji"], "✈️")
            check(post(phx), dict(refreshed, source="cache"))
            check(post('{"local_code":"00A"}')["airport"]["name"], "Total RF Heliport")
        print(mode, "passed", flush=True)


if __name__ == "__main__":
    if len(sys.argv) != 3:
        sys.exit("usage: python3 tests/sdk_smoke.py /path/to/linux/tarmac airports.csv")
    binary = Path(sys.argv[1]).resolve(strict=True)
    snapshot = Path(sys.argv[2]).resolve(strict=True)
    check(hashlib.sha256(snapshot.read_bytes()).hexdigest(), DIGEST)
    with tempfile.TemporaryDirectory() as tmp:
        for topology in ("split", "monolith", "fixture"):
            smoke(binary, Path(tmp), topology, snapshot)
