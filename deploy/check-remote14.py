#!/usr/bin/env python3
"""Check a Dash14 listener with credential-free requests."""

import json
import sys
from urllib.error import HTTPError, URLError
from urllib.parse import urlsplit
from urllib.request import HTTPRedirectHandler, Request, build_opener


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None


def main():
    if len(sys.argv) != 2:
        sys.exit("Usage: python3 deploy/check-remote14.py ORIGIN")
    origin = urlsplit(sys.argv[1])
    if (
        origin.scheme not in ("http", "https")
        or not origin.hostname
        or origin.username is not None
        or origin.path not in ("", "/")
        or origin.query
        or origin.fragment
    ):
        sys.exit("Use an HTTP(S) origin without a path or credentials.")

    opener = build_opener(NoRedirect())
    opener.addheaders = [("User-Agent", "dash14-remote14-smoke/1.0")]
    checks = [
        ("POST", "/api/v1/control/pair", 400, "invalid_request"),
        ("POST", "/api/v1/control/redeem", 401, "invalid_credentials"),
        ("GET", "/api/v1/control/game", 401, "invalid_credentials"),
    ]
    failed = False
    for method, path, status, code in checks:
        request = Request(origin.geturl().rstrip("/") + path, method=method)
        if method == "POST":
            request.data = b"{}"
            request.add_header("Content-Type", "application/json")
        try:
            response = opener.open(request, timeout=10)
        except HTTPError as error:
            response = error
        except (URLError, TimeoutError) as error:
            print(f"{method} {path}: {type(error).__name__}")
            failed = True
            continue
        with response:
            policies = {
                value.strip().lower()
                for header in response.headers.get_all("Cache-Control", [])
                for value in header.split(",")
            }
            cache_status = response.headers.get("CF-Cache-Status", "").upper()
            try:
                payload = json.loads(response.read(4096))
            except (ValueError, UnicodeError):
                payload = None
            ok = (
                response.code == status
                and response.headers.get_content_type() == "application/json"
                and payload == {"error": code}
                and "no-store" in policies
                and cache_status in {"", "BYPASS", "DYNAMIC"}
            )
            print(f"{method} {path}: HTTP {response.code} {'OK' if ok else 'FAIL'}")
            failed |= not ok
    return int(failed)


if __name__ == "__main__":
    sys.exit(main())
