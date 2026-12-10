#!/usr/bin/env python3
"""Safely audit auth policy for every OpenAPI operation without request bodies.

The script never submits credentials, OTPs, transaction payloads, or mutations.
It verifies that protected operations reject both missing and invalid bearer
credentials, and that public operations are not accidentally bearer-gated.
Requires PyYAML: python3 -m pip install PyYAML
"""

from __future__ import annotations

import argparse
import re
import sys
import urllib.error
import urllib.request
from pathlib import Path

import yaml


PATH_VALUES = {
    "id": "auth-audit-missing-resource",
    "sessionID": "a" * 64,
    "currency": "YER",
    "version": "1",
    "actor_role": "customer",
    "operation_type": "transfer",
    "role": "customer",
}
METHODS = {"get", "post", "put", "patch", "delete", "head"}


def request_status(url: str, method: str, token: str | None, timeout: float, client_ip: str | None) -> int:
    headers = {
        "Accept": "application/json",
        "Content-Type": "application/json",
        "User-Agent": "momken-wallet-auth-audit/1.0",
    }
    if token is not None:
        headers["Authorization"] = f"Bearer {token}"
    if client_ip:
        headers["X-Real-IP"] = client_ip
    request = urllib.request.Request(url, data=None, method=method.upper(), headers=headers)
    try:
        with urllib.request.urlopen(request, timeout=timeout) as response:
            return response.status
    except urllib.error.HTTPError as error:
        return error.code


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base-url", required=True, help="API origin, e.g. https://dev.wallet.momken.com")
    parser.add_argument("--openapi", default="internal/platform/apidocs/openapi.yaml", help="OpenAPI YAML path")
    parser.add_argument("--timeout", type=float, default=8.0)
    parser.add_argument("--client-ip", help="Optional X-Real-IP for loopback-only direct API tests")
    args = parser.parse_args()
    base_url = args.base_url.rstrip("/")

    with Path(args.openapi).open(encoding="utf-8") as source:
        document = yaml.safe_load(source)

    operations: list[tuple[str, str, bool]] = []
    for template, path_item in document.get("paths", {}).items():
        path = re.sub(r"\{([^}]+)\}", lambda match: PATH_VALUES.get(match.group(1), "auth-audit-missing"), template)
        for method, operation in path_item.items():
            if method.lower() not in METHODS:
                continue
            security = operation.get("security", document.get("security", []))
            operations.append((method.upper(), path, bool(security)))

    missing_failures: list[str] = []
    invalid_failures: list[str] = []
    throttled: list[str] = []
    protected_count = 0
    public_count = 0
    for method, path, protected in operations:
        url = base_url + path
        missing_status = request_status(url, method, None, args.timeout, args.client_ip)
        if protected:
            protected_count += 1
            if missing_status == 429:
                throttled.append(f"missing bearer: {method} {path}")
            elif missing_status not in (401, 403):
                missing_failures.append(f"missing bearer: {method} {path} -> {missing_status}")
            invalid_status = request_status(url, method, "invalid-auth-audit-token", args.timeout, args.client_ip)
            if invalid_status == 429:
                throttled.append(f"invalid bearer: {method} {path}")
            elif invalid_status not in (401, 403):
                invalid_failures.append(f"invalid bearer: {method} {path} -> {invalid_status}")
        else:
            public_count += 1
            if missing_status in (401, 403):
                missing_failures.append(f"public route incorrectly requires bearer: {method} {path} -> {missing_status}")

    print(f"OpenAPI operations checked: {len(operations)}")
    print(f"Protected operations: {protected_count}")
    print(f"Public operations: {public_count}")
    print(f"Protected routes rejecting missing bearer: {protected_count - sum('missing bearer:' in item for item in missing_failures)}")
    print(f"Protected routes rejecting invalid bearer: {protected_count - len(invalid_failures)}")
    print(f"Rate-limited checks (no access granted): {len(throttled)}")
    for failure in missing_failures + invalid_failures:
        print("FAIL:", failure)
    return 1 if missing_failures or invalid_failures else 0


if __name__ == "__main__":
    sys.exit(main())
