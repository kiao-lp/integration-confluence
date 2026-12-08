#!/usr/bin/env python3
"""Run the pinned historical HTTP client against the local TLS witness."""

import base64
import importlib
import json
from pathlib import Path
import ssl
import sys
import tempfile
from urllib.parse import quote, urlsplit
from urllib.request import build_opener, HTTPSHandler, HTTPRedirectHandler, ProxyHandler, Request


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class Loopback:
    """Keep the tested client's URL policy intact and use the test endpoint for transport."""

    def __init__(self, origin, pem):
        self.origin = origin
        self.client = build_opener(ProxyHandler({}), NoRedirect(), HTTPSHandler(context=ssl.create_default_context(cadata=pem)))

    def open(self, request, timeout):
        target = urlsplit(request.full_url)
        if target.scheme != "https" or target.username or target.netloc not in (
            urlsplit(self.origin).netloc, "api.bitbucket.org", "files.example.com"
        ):
            raise ValueError("destination hors recette")
        url = self.origin + target.path + ("?" + target.query if target.query else "")
        local = Request(url, data=request.data, method=request.get_method(), headers=dict(request.header_items()))
        return self.client.open(local, timeout=timeout)


def decode(value):
    return base64.urlsafe_b64decode(value + "=" * (-len(value) % 4))


def encode(data):
    return base64.urlsafe_b64encode(data).rstrip(b"=").decode()


def invoke(service, library, client, step, client_opts, work):
    method, path = step["method"], step["path"]
    query, reply = step.get("query", {}), step["response"]
    raw = "bytes" in reply or "Location" in reply.get("headers", {}) and method == "GET"
    blob_opts = client_opts if raw else {}
    if service == "jira":
        if "multipart" in step:
            part = step["multipart"]
            source = work / part["name"]
            source.write_bytes(decode(part["bytes"]))
            return client.upload(path.split("/")[-2], source, None)
        if raw:
            output = work / "attachment"
            client.download(path.rsplit("/", 1)[-1], output)
            result = {"bytes": encode(output.read_bytes())}
            output.unlink()
            return result
        return client.request(method, path, query=query, payload=step.get("body", library.NO_BODY))
    if service == "confluence":
        return client.request(method, path, query=query, payload=step.get("body", library.NO_BODY))
    with client.open(quote(path, safe="/"), method=method, query=query, body=step.get("body"),
                     log_download=raw and "/log" in path) as reply:
        if reply.status in (202, 204):
            return {"status": reply.status}
        if "application/json" in reply.headers.get("Content-Type", ""):
            return library.read_json(reply)
        if blob_opts.get("output"):
            path = work / "download"
            library.save_download(reply, path)
            data = path.read_bytes()
            path.unlink()
        elif "tail" in blob_opts:
            data = library.tail(reply, blob_opts["tail"])
        else:
            data = reply.read(blob_opts.get("head", -1))
        return {"bytes": encode(data)}


def main():
    spec = json.load(sys.stdin)
    service = spec["service"]
    sys.path.insert(0, sys.argv[1])
    library = importlib.import_module(service + "_client")
    origin, credential = spec["origin"], spec["credential"]
    authorization = base64.b64encode(("recipe-owner:" + credential).encode()).decode()
    if service == "jira":
        library.get_credentials = lambda: (origin, "recipe-owner", credential)
        client = library.JiraClient(raw=True)
    elif service == "confluence":
        library.credentials = lambda: (origin, authorization, credential)
        client = library.Client()
    else:
        client = library.Bitbucket(library.Credentials(credential))
    client.opener = Loopback(origin, spec["pem"])
    steps = spec["steps"]
    replies = []
    with tempfile.TemporaryDirectory(prefix="legacy-a2-") as folder:
        index = 0
        while index < len(steps):
            step = steps[index]
            replies.append(invoke(service, library, client, step, spec.get("client", {}), Path(folder)))
            status = step["response"]["status"]
            index += 2 if 300 <= status < 400 and step["method"] == "GET" else 1
    print(json.dumps(replies, ensure_ascii=False))


if __name__ == "__main__":
    main()
