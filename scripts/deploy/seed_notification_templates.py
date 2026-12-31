"""Check Monkeys login and discussion templates, creating missing entries only on --apply."""

import argparse
import http.client
import json
import os
from pathlib import Path
from urllib.parse import urlencode, urlsplit


def catalog():
    docs = Path(__file__).resolve().parents[2] / "documents"
    names = {f"{event}_{suffix}": channel
             for event in ("discussion_like", "discussion_comment", "discussion_reply", "login_detected")
             for suffix, channel in (("inapp", "in_app"), ("sse", "sse"))}
    entries = []
    for group in ("discussion", "core"):
        seed = docs / f"frn-{group}-templates.seed.json"
        for item in json.loads(seed.read_text(encoding="utf-8"))["templates"]:
            if item["name"] in names:
                if item["locale"] != "en" or item["channel"] != names[item["name"]]:
                    raise SystemExit(f"Unexpected channel or locale for {item['name']}")
                entries.append(item)
    if len(entries) != len(names) or {t["name"] for t in entries} != names.keys():
        raise SystemExit("Missing or duplicate template in the local seed files")
    return entries


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--apply", action="store_true", help="create missing templates and verify")
    args = parser.parse_args()
    base = urlsplit(os.environ["FRN_BASE_URL"].rstrip("/"))
    app_id, key = os.environ["FRN_APP_ID"], os.environ["FRN_API_KEY"]
    if (base.scheme not in ("http", "https") or not base.hostname or base.username
            or base.query or base.fragment or not base.path.endswith("/v1") or not app_id or not key):
        raise SystemExit("Check FRN_BASE_URL (ending in /v1), FRN_APP_ID and FRN_API_KEY")

    def request(path, payload=None):
        client = http.client.HTTPSConnection if base.scheme == "https" else http.client.HTTPConnection
        conn = client(base.hostname, base.port, timeout=15)
        try:
            conn.request("GET" if payload is None else "POST", base.path + "/templates/" + path,
                         None if payload is None else json.dumps(payload),
                         {"Authorization": "Bearer " + key, "Content-Type": "application/json"})
            res = conn.getresponse()
            if res.status not in (200, 201):
                raise SystemExit(f"FRN returned HTTP {res.status}. Stop and check the app and key.")
            return json.load(res)
        finally:
            conn.close()

    def lookup(name, status="active"):
        result = request("?" + urlencode(dict(name=name, status=status, locale="en", limit=2)))
        if result["total"] != len(result["templates"]):
            raise SystemExit(f"Ambiguous FRN response for {name}")
        return result["templates"]

    def missing(entries):
        pending = []
        for entry in entries:
            name = entry["name"]
            rows = lookup(name)
            if not rows:
                if lookup(name, "inactive") or lookup(name, "archived"):
                    raise SystemExit(f"{name} was disabled. Review in FRN before continuing.")
                pending.append(entry)
                continue
            row = rows[0]
            if (len(rows) != 1 or row["app_id"] != app_id or row["status"] != "active"
                    or any(row[k] != entry[k] for k in ("name", "channel", "locale"))
                    or not row["body"] or not set(row.get("variables") or []).issubset(entry["variables"])):
                raise SystemExit(f"Conflicting template {name}. Review in FRN without overwriting it.")
        return pending

    entries = catalog()
    # FRN scopes seed requests by API key, not by an app ID in the payload.
    existing = request("?status=active&limit=1")["templates"]
    if not existing or existing[0]["app_id"] != app_id:
        raise SystemExit("Expected an existing Monkeys app. Check the FRN key, environment and app ID.")
    pending = missing(entries)
    print(f"Active {len(entries) - len(pending)}/{len(entries)}. Missing:", ", ".join(t["name"] for t in pending) or "none")
    if not args.apply or not pending:
        return
    result = request("seed", {"templates": pending})
    print(f"Created {result['created']}, skipped {result['skipped']}, errors {result['errors']}")
    if (result["errors"] or result["created"] + result["skipped"] != len(pending)
            or missing(entries)):
        raise SystemExit("Incomplete seed. Inspect FRN and run a fresh check before deploying.")
    print("Verified all eight active templates.")


if __name__ == "__main__":
    try:
        main()
    except (OSError, http.client.HTTPException, ValueError, KeyError, TypeError) as exc:
        raise SystemExit(f"FRN setup failed ({type(exc).__name__}). Check configuration and rerun without --apply.") from None
