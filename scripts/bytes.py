#!/usr/bin/env python3
"""Read bounded broker bytes or save the result to an exclusively created file."""

import argparse
import json
import os
from pathlib import Path
import subprocess
import sys
from tempfile import NamedTemporaryFile


def call(envelope):
    shell = Path(__file__).with_name("appel.sh")
    return subprocess.run(["sh", shell], input=envelope, capture_output=True, check=False)


def count(value):
    result = int(value)
    if not 1 <= result <= 65536:
        raise argparse.ArgumentTypeError("la taille doit être comprise entre 1 et 65536")
    return result


def save(data, destination):
    with NamedTemporaryFile(dir=destination.parent) as output:
        output.write(data)
        output.flush()
        os.link(output.name, destination)


def unique_step(envelope):
    request = json.loads(envelope)
    if request["operation"] != "bitbucket.pipeline.log":
        raise ValueError("--implicit-step exige bitbucket.pipeline.log")
    run = {k: v for k, v in request["resource"].items() if k != "step"}
    run["type"] = "pipeline"
    listed = call(json.dumps({"integration": "bitbucket", "operation": "bitbucket.pipeline.steps",
                              "resource": run, "parameters": {}}).encode())
    if listed.returncode:
        sys.stdout.buffer.write(listed.stdout)
        raise ValueError("la lecture des steps a échoué")
    items = json.loads(listed.stdout)["items"]
    if len(items) != 1:
        raise ValueError("le pipeline doit avoir exactement un step")
    request["resource"]["step"] = items[0]["uuid"]
    return json.dumps(request).encode()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--head", type=count)
    mode.add_argument("--tail", type=count)
    mode.add_argument("--output", type=Path)
    parser.add_argument("--implicit-step", action="store_true")
    args = parser.parse_args()
    try:
        if args.output and os.path.lexists(args.output):
            raise FileExistsError("la destination existe déjà")
        envelope = sys.stdin.buffer.read(65537)
        if len(envelope) > 65536:
            raise ValueError("l'enveloppe dépasse 64 Kio")
        result = call(unique_step(envelope) if args.implicit_step else envelope)
        if result.returncode:
            sys.stdout.buffer.write(result.stdout)
            sys.stderr.buffer.write(result.stderr)
            return result.returncode
        if args.output:
            save(result.stdout, args.output)
        else:
            sys.stdout.buffer.write(result.stdout[:args.head] if args.head else result.stdout[-args.tail:])
    except (OSError, ValueError, KeyError) as exc:
        print(str(exc), file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    sys.exit(main())
