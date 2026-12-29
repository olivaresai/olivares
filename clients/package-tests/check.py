# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: Apache-2.0
"""Install the Community SDKs built from an exported source tree into a separate consumer directory.

The helpers take the documents, entry points and build options as arguments, so a licensed source tree can run
the same consumer checks on its own entry points without this file naming them.
"""

import hashlib
from importlib import import_module, metadata, util
import json
import os
from pathlib import Path
import re
import subprocess
import sys
from xml.etree import ElementTree


def run(*args, **kwargs):
    return subprocess.run(args, check=True, text=True, **kwargs)


def contract(documents):
    methods, downloads, hashes = {}, set(), []
    for name in ("openapi.json", "openapi.beta.json"):
        raw = (documents / name).read_bytes()
        hashes.append(hashlib.sha256(raw).hexdigest())
        doc = json.loads(raw)
        for path, item in doc["paths"].items():
            parts = []
            for segment in path.strip("/").split("/"):
                if segment.startswith("{"):
                    parts.append("by")
                parts.extend(re.findall(r"[a-z0-9]+", segment.lower()))
            for verb in item.keys() & {"get", "put", "patch", "post", "delete", "head", "options", "trace"}:
                name = verb + "".join(p.capitalize() for p in parts)
                methods["_".join([verb, *parts])] = name
                answer = item[verb]["responses"].get("200", {}).get("content", {})
                if answer and not any(t == "application/json" or t.startswith("text/") for t in answer):
                    downloads.add(name)  # a file, which need not be text
    return methods, downloads, hashlib.sha256(":".join(hashes).encode()).hexdigest()


def python_package(source):
    run(sys.executable, "-m", "pip", "wheel", "--no-deps", "--wheel-dir", ".", source / "clients/python")
    wheel, = Path.cwd().glob("*.whl")
    site = Path.cwd() / "site"
    run(sys.executable, "-m", "pip", "install", "--no-index", "--no-deps", "--target", site, wheel)
    sys.path.insert(0, str(site))
    sdk = import_module("olivares_client")
    assert Path(sdk.__file__).is_relative_to(site)
    assert metadata.version("olivares-client") == sdk.__version__
    assert sdk.__version__.split(".")[0] == sdk.API_VERSION.removeprefix("v")
    return sdk


def python_surface(api, generated, methods, digest):
    client = api.Client("https://sdk.example")
    for name in api.__all__:
        getattr(api, name)
    dtos = {n for n, v in vars(generated).items() if not n.startswith("_") and hasattr(v, "__required_keys__")}
    for name in dtos:
        assert name in api.__all__ and getattr(api, name) is getattr(generated, name), name
    operations = {n for n in vars(api.OperationsMixin) if not n.startswith("_")}
    assert operations == methods.keys(), operations ^ methods.keys()
    assert all(callable(getattr(client, name)) for name in operations)
    assert api.SPEC_HASH == digest
    return dtos


def python_client(source, methods, digest):
    sdk = python_package(source)
    dtos = python_surface(sdk, sdk._operations, methods, digest)
    # The Community package carries no licensed entry point and no licensed types.
    assert not any(n.startswith("SessionsCommunication") for n in vars(sdk))
    assert util.find_spec("olivares_client.licensed") is None
    return sorted(dtos)


def typescript_client(source, methods, downloads, digest, dtos, module="@olivaresai/client",
                      generated="/operations.gen.d.ts", community=True):
    package = source / "clients/typescript"
    run("pnpm", "install", "--frozen-lockfile", cwd=package)
    run("pnpm", "run", "build", cwd=package)
    run("npm", "pack", "--ignore-scripts", "--pack-destination", Path.cwd(), cwd=package)
    archive, = Path.cwd().glob("*.tgz")
    run("npm", "install", "--offline", "--ignore-scripts", "--no-audit", "--no-fund", archive)
    consumer = Path("consumer.mts")
    consumer.write_text(f'import {{ Client, SPEC_HASH, type {", type ".join(dtos)} }} from "{module}";\n'
                        'export const client = new Client({endpoint: "https://sdk.example"});\n'
                        'export { SPEC_HASH };\n')
    compiler = package / "node_modules/typescript"
    run("node", compiler / "bin/tsc", "--module", "nodenext", "--target", "es2022",
        "--strict", "--types", "node", "--typeRoots", package / "node_modules/@types", consumer)
    script = """
import assert from 'node:assert/strict';
import {createRequire} from 'node:module';
import {readFileSync} from 'node:fs';
import {API_VERSION, VERSION} from '@olivaresai/client';
import {client, SPEC_HASH} from './consumer.mjs';
const require = createRequire(import.meta.url);
const ts = require(process.argv[1]);
const program = ts.createProgram(['consumer.mts'], {module: ts.ModuleKind.NodeNext});
const checker = program.getTypeChecker();
const spec = program.getSourceFile('consumer.mts').statements[0].moduleSpecifier;
const publicModule = checker.getSymbolAtLocation(spec);
const symbols = checker.getExportsOfModule(publicModule);
const publicNames = new Set(symbols.map(s => s.name));
const generated = process.argv[2];
const file = program.getSourceFiles().find(f => f.fileName.endsWith('/@olivaresai/client/dist' + generated));
assert(file, generated);
for (const sym of checker.getExportsOfModule(checker.getSymbolAtLocation(file))) {
  assert(publicNames.has(sym.name), 'missing package export: ' + sym.name);
}
const names = symbols.map(s => s.name).filter(n => /^(SessionsCommunication|AuthCapability)/.test(n));
const methods = Object.getOwnPropertyNames(Object.getPrototypeOf(client)).filter(n => n !== 'constructor');
assert(methods.every(n => typeof client[n] === 'function'));
assert.equal(JSON.parse(readFileSync('node_modules/@olivaresai/client/package.json')).version, VERSION);
assert.equal('v' + VERSION.split('.')[0], API_VERSION);
if (process.argv[3] === 'community') {
  await assert.rejects(import('@olivaresai/client/editions/licensed'),
    e => ['ERR_MODULE_NOT_FOUND', 'ERR_PACKAGE_PATH_NOT_EXPORTED'].includes(e.code));
}
console.log(JSON.stringify([SPEC_HASH, names, methods]));
"""
    result = run("node", "--input-type=module", "-e", script, compiler, generated,
                 "community" if community else "other", stdout=subprocess.PIPE)
    spec_hash, names, operations = json.loads(result.stdout)
    assert spec_hash == digest
    assert set(names) == set(dtos), set(names) ^ set(dtos)
    expected = set(methods.values())
    # The two optional-body operations also retain their published bodyless overload.
    expected |= {n + "WithBody" for n in expected if n in {
        "postV1MSessionsRunsByRefCleanup", "postV1MSessionsRunsByRefResume"}}
    # A download has a second method, which returns its bytes.
    expected |= {n + "Bytes" for n in downloads}
    assert set(operations) == expected, set(operations) ^ expected


def go_java_clients(source, go_tags=(), java_client="Client"):
    # Go advertises its version in the client. A v1 module has an unsuffixed path.
    module = "github.com/olivaresai/olivares/clients/go"
    env = {**os.environ, "GOWORK": "off", "GOPROXY": "off"}
    run("go", "mod", "init", "example.invalid/sdk-consumer", env=env)
    run("go", "mod", "edit", "-require=" + module + "@v1.0.0",
        "-replace=" + module + "=" + str(source / "clients/go"), env=env)
    Path("main.go").write_text(f'''package main
import (
    "fmt"
    "strings"

    sdk "{module}"
)

func main() {{
    client, err := sdk.New("https://sdk.example", "")
    if err != nil {{
        panic(err)
    }}
    if client == nil || "v" + strings.Split(sdk.Version, ".")[0] != sdk.APIVersion {{
        panic("Go client construction or API version mismatch")
    }}
    fmt.Println("Go client", sdk.Version, sdk.APIVersion)
}}
''')
    run("go", "run", *go_tags, "-mod=mod", ".", env=env)
    package = source / "clients/java"
    version = ElementTree.parse(package / "pom.xml").findtext("{*}version")
    Path("classes").mkdir()
    run("javac", "-encoding", "UTF-8", "--release", "17", "-d", "classes", *sorted((package / "src/main/java").rglob("*.java")))
    run("jar", "--create", "--file", "client.jar", "-C", "classes", ".")
    Path("Consumer.java").write_text(f'''import ai.olivares.client.{java_client};
import ai.olivares.client.ApiMetadata;
class Consumer {{
    public static void main(String[] args) {{
        var client = {java_client}.of("https://sdk.example", "");
        String major = "v" + args[0].split("[.]")[0];
        if (client == null || !{java_client}.VERSION.equals(args[0]) || !ApiMetadata.API_VERSION.equals(major)) {{
            throw new AssertionError("Java client construction or API version mismatch");
        }}
        System.out.println("Java client " + {java_client}.VERSION + " " + ApiMetadata.API_VERSION);
    }}
}}
''')
    run("java", "--class-path", "client.jar", "Consumer.java", version)


def enter_consumer(source, consumer):
    source, consumer = Path(source).resolve(), Path(consumer).resolve()
    assert not consumer.is_relative_to(source)
    assert not consumer.is_relative_to(Path(__file__).resolve().parents[2])
    consumer.mkdir()
    os.chdir(consumer)
    return source


if __name__ == "__main__":
    source = enter_consumer(*sys.argv[1:])
    methods, downloads, digest = contract(source / "web/openapi")
    dtos = python_client(source, methods, digest)
    print(f"community installed Python client: {len(methods)} operations, {len(dtos)} DTOs", flush=True)
    typescript_client(source, methods, downloads, digest, dtos)
    print("community installed TypeScript client: public declarations and operations match", flush=True)
    go_java_clients(source)
    print(f"community: imported four clients, {len(methods)} document operations, {len(dtos)} typed DTOs")
