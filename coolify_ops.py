#!/usr/bin/env python3
"""One-off Coolify ops untuk deploy Vrynet. TIDAK PERNAH print secret.

- Generate ADMIN_PASSWORD + KEY_ENCRYPTION_KEY + POSTGRES_PASSWORD, simpan
  ke ~/workspace/vrynet/credentials/vrynet.env (mode 600).
- Baca LITELLM_MASTER_KEY dari ~/workspace/litellm-proxy/credentials/keys.env.
- Buat Postgres vrynet-db + aplikasi vrynet + env + domain.
- Deploy dipicu terpisah (coolify.py deploy) supaya build bisa dipantau.
"""
import json
import os
import secrets
import sys

sys.path.insert(0, "/home/hatch/workspace/custom-connectors/custom.coolify/bin")
from coolify import call, NoRedirect

PROJECT_UUID = "ys3cme00exvkcvronepttoaa"   # My App
SERVER_UUID = "yyyinhi1ggvogmatzzpe20e5"    # localhost
DEST_UUID = "las7zbu1eplz0inmmmo5d5eq"      # coolify destination

CREDS_DIR = os.path.expanduser("~/workspace/vrynet/credentials")
CREDS_FILE = os.path.join(CREDS_DIR, "vrynet.env")
LITELLM_KEYS = os.path.expanduser("~/workspace/litellm-proxy/credentials/keys.env")


def load_keys(path):
    keys = {}
    with open(path) as f:
        for line in f:
            line = line.strip()
            if line and "=" in line and not line.startswith("#"):
                k, v = line.split("=", 1)
                keys[k.strip()] = v.strip().strip('"').strip("'")
    return keys


def get_or_create_creds():
    os.makedirs(CREDS_DIR, exist_ok=True)
    if os.path.exists(CREDS_FILE):
        return load_keys(CREDS_FILE)
    creds = {
        "ADMIN_PASSWORD": secrets.token_urlsafe(24),
        "KEY_ENCRYPTION_KEY": secrets.token_hex(32),
        "POSTGRES_PASSWORD": secrets.token_urlsafe(24),
    }
    with open(CREDS_FILE, "w") as f:
        for k, v in creds.items():
            f.write(f"{k}={v}\n")
    os.chmod(CREDS_FILE, 0o600)
    return creds


def create_postgres(creds):
    body = {
        "server_uuid": SERVER_UUID,
        "destination_uuid": DEST_UUID,
        "project_uuid": PROJECT_UUID,
        "environment_name": "production",
        "name": "vrynet-db",
        "description": "Postgres untuk Vrynet (orders jualan kredit)",
        "postgres_user": "vrynet",
        "postgres_password": creds["POSTGRES_PASSWORD"],
        "postgres_db": "vrynet",
        "instant_deploy": True,
    }
    return call("POST", "/databases/postgresql", body)


def create_app():
    body = {
        "project_uuid": PROJECT_UUID,
        "server_uuid": SERVER_UUID,
        "destination_uuid": DEST_UUID,
        "environment_name": "production",
        "git_repository": "https://github.com/avriyyy/vrynet.git",
        "git_branch": "main",
        "build_pack": "dockerfile",
        "dockerfile_location": "/Dockerfile",
        "ports_exposes": "8080",
        "name": "vrynet",
        "description": "Vrynet - jual kredit Muse Spark 1.3 Contributor via LiteLLM + SumoPod QRIS",
        "instant_deploy": False,
    }
    return call("POST", "/applications/public", body)


def set_env(app_uuid, key, value):
    body = {"key": key, "value": value, "is_literal": False,
            "is_multiline": False, "is_preview": False}
    return call("POST", f"/applications/{app_uuid}/envs", body)


def call_long(method, path, body=None, timeout=120):
    import urllib.request
    import urllib.error
    sys.path.insert(0, "/opt/muse/skills/custom-connector-setup/bin")
    from dynamic_credentials import add_surrogate_to_request, read_json_response
    url = "https://coolify.apriyudha.my.id/api/v1" + path
    data = json.dumps(body).encode() if body is not None else None
    request = urllib.request.Request(url, data=data, method=method)
    request.add_header("Accept", "application/json")
    request.add_header("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
    if data is not None:
        request.add_header("Content-Type", "application/json")
    add_surrogate_to_request(request, "custom.coolify", allowed_hosts=["coolify.apriyudha.my.id"])
    try:
        with urllib.request.build_opener(NoRedirect()).open(request, timeout=timeout) as response:
            return read_json_response(response)
    except urllib.error.HTTPError as e:
        print(f"HTTP {e.code}: {e.read().decode()[:500]}", file=sys.stderr)
        raise


def set_domain(app_uuid, domains):
    return call_long("PATCH", f"/applications/{app_uuid}", {"domains": domains})


def setup_envs(app_uuid, db_uuid, creds, master_key):
    db_url = ("postgres://vrynet:" + creds["POSTGRES_PASSWORD"] +
              f"@{db_uuid}:5432/vrynet")
    envs = {
        "DATABASE_URL": db_url,
        "LITELLM_MASTER_KEY": master_key,
        "LITELLM_BASE_URL": "https://litellm.apriyudha.my.id",
        "SUMOPOD_API_KEY": "PASTE_SANDBOX_KEY_DI_SINI",
        "SUMOPOD_BASE_URL": "https://api-pay-sandbox.sumopod.com",
        "PAYMENT_MODE": "sandbox",
        "SUMOPOD_WEBHOOK_SECRET": "PASTE_WEBHOOK_SECRET_DI_SINI",
        "SUMOPOD_WEBHOOK_TOKEN": "PASTE_WEBHOOK_TOKEN_DI_SINI",
        "SUMOPOD_VERIFICATION_METHOD": "signature",
        "ADMIN_PASSWORD": creds["ADMIN_PASSWORD"],
        "KEY_ENCRYPTION_KEY": creds["KEY_ENCRYPTION_KEY"],
        "BASE_URL": "https://vrynet.apriyudha.my.id",
        "PORT": "8080",
    }
    for key in envs:
        set_env(app_uuid, key, envs[key])
        print(f"OK env {key}")
    return True


if __name__ == "__main__":
    cmd = sys.argv[1]
    creds = get_or_create_creds()
    if cmd == "create_postgres":
        print(json.dumps(create_postgres(creds), indent=2))
    elif cmd == "create_app":
        print(json.dumps(create_app(), indent=2))
    elif cmd == "set_env":
        print(json.dumps(set_env(sys.argv[2], sys.argv[3], sys.argv[4]), indent=2))
    elif cmd == "setup_envs":
        master = load_keys(LITELLM_KEYS)["LITELLM_MASTER_KEY"]
        setup_envs(sys.argv[2], sys.argv[3], creds, master)
    elif cmd == "set_domain":
        print(json.dumps(set_domain(sys.argv[2], sys.argv[3]), indent=2))
    elif cmd == "get_app":
        print(json.dumps(call("GET", f"/applications/{sys.argv[2]}"), indent=2))
    elif cmd == "get_db":
        print(json.dumps(call("GET", f"/databases/{sys.argv[2]}"), indent=2))
