#!/usr/bin/env bash
# Render only, without a Docker daemon, user .env or inherited Compose settings.
set -euo pipefail
root=$(cd -- "$(dirname -- "$0")/.." && pwd)
if docker compose version >/dev/null 2>&1; then
  compose=(docker compose)
else
  compose=(docker-compose)
fi

python3 -I - "${compose[@]}" -p gateway-test --env-file /dev/null -f "$root/compose.yaml" <<'PY'
import json, os, subprocess, sys

env = {"PATH": os.environ["PATH"], "HOME": os.environ["HOME"], "COMPOSE_DISABLE_ENV_FILE": "1"}
if "DOCKER_CONFIG" in os.environ:
    env["DOCKER_CONFIG"] = os.environ["DOCKER_CONFIG"]
for key in ("MASTER_KEY", "AUTH_SECRET", "POSTGRES_PASSWORD", "APP_DB_PASSWORD", "PROJECTION_DB_PASSWORD"):
    env[key] = "test-primary-" + key

core = {"postgres", "migrate", "provision", "app", "worker"}
new = {"gateway-new-api"}
stores = {"gateway-sub-db", "gateway-sub-redis"}
sub = {"gateway-sub2api"} | stores
data = {
    "gateway-new-api": "gateway-new-data",
    "gateway-sub2api": "gateway-sub-data",
    "gateway-sub-db": "gateway-sub-db-data",
    "gateway-sub-redis": "gateway-sub-redis-data",
}
ports = {"app": 8080, "gateway-new-api": 3000, "gateway-sub2api": 8081}

def check(profiles, extra):
    cmd = sys.argv[1:] + [arg for p in profiles for arg in ("--profile", p)] + ["config"]
    subprocess.run(cmd + ["--quiet"], env=env, check=True)
    config = json.loads(subprocess.check_output(cmd + ["--format", "json"], env=env))
    services = config["services"]
    assert set(services) == core | extra, (profiles, sorted(services))
    if sub <= extra:
        assert config["networks"]["sub-backend"]["internal"] is True
        assert stores <= set(services["gateway-sub2api"]["depends_on"])

    for name, service in services.items():
        rendered = json.dumps(service)
        assert "docker.sock" not in rendered, name
        published = [(p.get("host_ip"), int(p["published"])) for p in service.get("ports", [])]
        expected = [("127.0.0.1", ports[name])] if name in ports else []
        assert published == expected, name
        mounts = service.get("volumes", [])
        if name not in data:
            assert all(v["type"] != "volume" or v["source"] == "postgres-data" for v in mounts), name
            continue
        assert "test-primary-" not in rendered, name
        image = service["image"].split("/")[-1]
        assert ":" in image and ":latest" not in image, name
        networks = {"sub-backend"} if name in stores else {"default"}
        volumes = {data[name]: False}
        if name in stores:
            volumes[name + "-auth"] = False
        if name == "gateway-sub2api":
            networks.add("sub-backend")
            volumes.update({store + "-auth": True for store in stores})
        assert set(service["networks"]) == networks, name
        assert all(v.get("read_only") for v in mounts if v["type"] == "bind"), name
        actual = {v["source"]: v.get("read_only", False) for v in mounts if v["type"] == "volume"}
        assert actual == volumes, name
    print("Compose profiles OK:", ", ".join(profiles) or "default", flush=True)

check([], set())
check(["business-qa"], {"qa-provider"})
check(["new-api"], new)
check(["sub2api"], sub)
check(["new-api", "sub2api"], new | sub)
PY
