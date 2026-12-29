---
title: Documents
description: Local MarkItDown conversion to Markdown; originals retained, optional local OCR.
---

**Edition:** every edition, from Olivares AI Community up.

Local MarkItDown conversion to Markdown; originals retained, optional local OCR.


PDF, DOCX, PPTX, XLSX, HTML, CSV, JSON, XML, EPUB and ZIP documents are converted locally by Microsoft MarkItDown. Attach one in the session composer, upload one to My files, or mention a document in the session folder with `@path` (`@"path with spaces.pdf"` for spaces). The agent receives Markdown as untrusted document content. Image attachments retain their native image delivery while OCR is off.

Conversion preserves the original. A Markdown companion is created beside it; session uploads and mentions use a unique companion name so earlier files remain intact. The Documents module is enabled on new installations and can be switched off in Settings > Modules. A disabled module or missing converter refuses explicit uploads and CLI conversions. Previously converted attachments remain available.

Only binary document mentions (PDF, DOCX, PPTX, XLSX, EPUB and ZIP) expand automatically. Text formats such as JSON remain plain text. If a mention cannot be safely opened, converted or given a Markdown companion, the message is sent as written without expansion. Mentions never expand recursively inside converted content.

On the engine host, `olivares files convert report.pdf` creates `report.pdf.md` and prints its path. `--json` prints `{"path":"..."}`. An existing companion is never replaced. Exit codes are 0 for success, 1 for conversion failure and 2 for invalid arguments.

The packaged converter has no network access, plugins or provider credentials. The engine passes only the document's bounded bytes through stdin, not a user folder. Linux Landlock (ABI 1 or later, covering Debian 12 and later supported Linux systems) and the offline read-only syscall filter are required; kernels with Landlock ABI 3 or later enforce Landlock truncation restriction as an additional layer. Where SELinux enforces, and on Debian and Ubuntu with AppArmor, the converter also runs in a domain or under a profile of its own (`olivares_documents_t`, `olivares-documents`), and `olivares doctor` says whether it does under `document-converter-confinement`; AppArmor rules of your own go in `/etc/apparmor.d/local/olivares-documents`. On hosts whose kernel lacks Linux Landlock, conversion is refused and **Settings > Modules** reports Documents as unavailable. Conversion has a 64 MiB input/output ceiling. The converter process has a 30-second wall-clock deadline, a 25-second CPU limit and a 768 MiB address-space limit. With OCR configured, each page sent to the OCR endpoint has 60 seconds (5 to connect), and the whole conversion, OCR included, ends at 120 seconds. The composer attaches a document of up to 64 MiB; images keep the tools' 3.75 MiB limit. Missing format dependencies, confinement failures and empty results from non-scanned formats are errors.

Server ISO and container images carry the hash-locked Python dependency closure from `modules/documents/requirements.txt`; no Python packages are installed during conversion. Debian/Ubuntu (`.deb`) and RHEL/AlmaLinux/Rocky/Fedora/openSUSE (`.rpm`) package installs receive the same hash-locked closure (with a bundled standalone Python 3.12 runtime) through the `olivares-documents` package, which `olivares` recommends so fresh installs from `packages.olivares.ai` (`apt install olivares`, `dnf install olivares`) and upgrades with `apt-get install --only-upgrade olivares` or `dnf upgrade olivares` install it automatically (or pass beside `olivares` when installing release files directly). Upgrades run with `apt-get upgrade` (without `--with-new-pkgs`), `unattended-upgrades`, or `zypper update olivares` do not install newly recommended packages automatically: after upgrading from an earlier release that did not ship `olivares-documents` through those routes, install the converter once with `sudo apt install olivares-documents` (Debian/Ubuntu) or `sudo zypper install --allow-unsigned-rpm ./olivares-documents_<version>_linux_<arch>.rpm` / `sudo zypper install olivares-documents` (openSUSE).

Tarball, Alpine `.apk`, Arch Linux, and macOS installs do not include the converter: Alpine `.apk` is excluded because `onnxruntime` (required by `markitdown` via `magika`) publishes only `manylinux` glibc wheels and has no `musllinux` wheel for `x86_64` or `aarch64`, while the other 36 locked packages are pure Python or ship `musllinux` wheels. To convert documents from a tarball, Alpine `.apk`, Arch Linux, or macOS host, run Olivares AI with the container image (`ghcr.io/olivaresai/olivares`) or Olivares AI Server (or use a `.deb`/`.rpm` Linux host with `olivares-documents`). On hosts without `/usr/lib/olivares/markitdown` or without Linux Landlock, **Settings > Modules** reports Documents as unavailable, the session composer notes that images still attach while document conversion is unavailable, and document upload returns HTTP 422 naming an action available for that installation (`olivares-documents` on `.deb`/`.rpm`, or the container image / Olivares AI Server on tarball, `.apk`, Arch, and macOS). MarkItDown is MIT-licensed; wheel license texts, standalone Python runtime library licenses, and the package SPDX 2.3 SBOM ship under `/usr/share/doc/olivares-documents/` (`third-party/python-wheels/MANIFEST.tsv`, `third-party/python-runtime/`, and `olivares-documents.spdx.json`).

## Scanned pages and OCR

OCR is optional and off by default. Enable Scanned documents (OCR) in Settings > Modules after an administrator sets `document_ocr` in the engine's existing `OLIVARES_SOURCES_CONFIG` JSON file. Turning OCR off restores MarkItDown conversion and prevents OCR requests. The Documents module remains the one conversion path and can be disabled in Settings > Modules. For example, merge this field into that file, using the digest of the already provisioned model:

```json
{
  "document_ocr": {
    "endpoint": "http://127.0.0.1:10000/v1",
    "model": "Unlimited-OCR-2@sha256:<64 lowercase hex digits>"
  }
}
```

Provision Unlimited-OCR 2 through the deployment's model-provisioning path before enabling this setting. Verify and pin the weights by SHA-256, then serve that immutable snapshot through SGLang using the matching digest-qualified `--served-model-name`. Conversion never installs packages or downloads weights, including at session start. The endpoint is administrator-controlled; the served alias is a declaration of that deployment's pinned snapshot, not remote attestation of its weights. Model code and weights are MIT-licensed. Follow the [upstream serving instructions](https://github.com/baidu/Unlimited-OCR) for the required SGLang wheel and GPU setup. CPU inference is for one-page tests only.

Only pages without text are sent for OCR. The offline helper detects PDF text layers and renders those pages using the already packaged PDF dependencies. Images are decoded and resized in the same confined helper. With OCR on, PDF companions retain page numbers and text pages. Without an endpoint, PDFs use the original MarkItDown output and limits; a PDF with no extracted text fails with the named error `this page has no text layer; OCR is off (Settings > Modules)` and no network request is made. Native image attachment delivery is retained until OCR is configured and the Documents module is running; with OCR configured, the agent receives the image's Markdown companion.

An endpoint must use a loopback address, `localhost`, or a literal IP assigned to this engine host. Remote OCR endpoints are refused. Proxies and redirects are disabled. URL credentials, query strings and fragments are rejected. Endpoint failures, empty responses, and oversized output refuse conversion with a named error. Input and output remain bounded at 64 MiB; rendered images are limited to 2048 pixels on the longest side.

Local CLI conversions use the same path: `olivares files convert scan.pdf --ocr-endpoint http://127.0.0.1:10000/v1 --ocr-model Unlimited-OCR-2@sha256:<digest>`. The endpoint must be local; the model flag declares the provisioned snapshot and does not verify served weights. With no flags OCR is off. Originals are preserved in either mode.
