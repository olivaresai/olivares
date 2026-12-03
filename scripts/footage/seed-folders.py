#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Write the demo company's folders for the recorded journeys, and its accounting database rows.

    seed-folders.py --out DIR [--sql FILE] [--dry-run]

DIR gets the four folders of the sample cast, the ones the journeys register in the console:
  finance-reports/      three supplier invoices (PDF, one page each, with their lines) and a price list
  legal-contracts/      a services agreement and a data-processing annex (Markdown)
  platform-api/         a Git repository with a small invoice-export tool and three commits by the
                        demo developer, Noah Bennett
  operations-runbooks/  a runbook for a late shipment (Markdown)
--sql writes the accounting database: one `invoices` table with the year's invoices, so a
question about this quarter's total has one exact answer (printed at the end).

Everything is invented: the company Larkspur Freight (the sample cast of 2026-11-20), its people
and suppliers, and every address on the reserved .example domain, so no name, e-mail or number on
screen belongs to anyone. The output is the same on every run (fixed dates, fixed commit times); an
existing DIR is refused.
"""
import argparse
import os
import subprocess
import sys

COMPANY = "Larkspur Freight"
DOMAIN = "larkspur.example"
DEVELOPER = ("Noah Bennett", "noah.bennett@" + DOMAIN)
FINANCE, LEGAL, REPOSITORY, OPERATIONS = "finance-reports", "legal-contracts", "platform-api", "operations-runbooks"
SUPPLIERS = ["Ledgerleaf Paper Co.", "Brightdesk Furniture", "Quillstone Software"]
# (number, supplier, date, [(description, quantity, unit price in cents)])
INVOICES = [
    ("LL-2026-0412", 0, "2026-10-06", [("Recycled copy paper, letter, case of 10 reams", 12, 2890), ("Archive boxes", 40, 315)]),
    ("BD-2026-1187", 1, "2026-10-21", [("Standing desk, oak", 4, 48900), ("Monitor arm", 4, 7450), ("Delivery", 1, 6000)]),
    ("QS-2026-0093", 2, "2026-11-03", [("Accounting suite, annual seat", 6, 21000), ("Onboarding session", 1, 45000)]),
]
# Sales tax in percent: a US cast pays sales tax in US dollars, not VAT in euros.
SALES_TAX = 8


def total(lines):
    net = sum(q * p for _, q, p in lines)
    return net, net * SALES_TAX // 100


def money(cents):
    return "%d.%02d USD" % divmod(cents, 100)


def pdf(lines_of_text):
    """A one-page PDF with the given lines in Helvetica: enough for a real viewer and a real agent."""
    stream = ["BT", "/F1 11 Tf", "14 TL", "56 730 Td"]
    for text in lines_of_text:
        safe = text.replace("\\", "\\\\").replace("(", "\\(").replace(")", "\\)")
        stream.append("(%s) '" % safe)
    stream.append("ET")
    body = "\n".join(stream).encode("latin-1")
    objects = [b"<< /Type /Catalog /Pages 2 0 R >>",
               b"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
               b"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
               b"<< /Length %d >>\nstream\n" % len(body) + body + b"\nendstream",
               b"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>"]
    out, offsets = bytearray(b"%PDF-1.4\n"), []
    for i, obj in enumerate(objects, 1):
        offsets.append(len(out))
        out += b"%d 0 obj\n" % i + obj + b"\nendobj\n"
    xref = len(out)
    out += b"xref\n0 %d\n0000000000 65535 f \n" % (len(objects) + 1)
    out += b"".join(b"%010d 00000 n \n" % o for o in offsets)
    out += b"trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n" % (len(objects) + 1, xref)
    return bytes(out)


def invoice_text(number, supplier, date, lines):
    net, tax = total(lines)
    text = [SUPPLIERS[supplier], "INVOICE " + number, "Date: " + date, "Bill to: %s, billing@%s" % (COMPANY, DOMAIN), ""]
    text += ["%-40s %4d x %12s = %12s" % (d, q, money(p), money(q * p)) for d, q, p in lines]
    text += ["", "Net: " + money(net), "Sales tax %d%%: %s" % (SALES_TAX, money(tax)), "Total: " + money(net + tax)]
    return text


AGREEMENT = """# Services agreement

Between %s (the client) and Quillstone Software (the provider).

1. The provider licenses six seats of its accounting suite for one year from 2026-11-01.
2. Fees are invoiced yearly in advance and paid within 30 days.
3. Either party may end the agreement with 60 days' written notice.
4. Client data stays in the client's own servers; the provider receives none of it.
""" % COMPANY
ANNEX = """# Data-processing annex

The provider processes no personal data on behalf of %s. Support sessions are held on the
client's screen, with the client present, and leave no copy with the provider.
""" % COMPANY
TOOL = '''"""Export invoices from the accounting database as CSV."""
import csv
import sys


def export(rows, out=sys.stdout):
    writer = csv.writer(out)
    writer.writerow(["number", "supplier", "date", "net_cents", "tax_cents"])
    for row in rows:
        writer.writerow(row)
'''
RUNBOOK = """# Runbook: a shipment is late at the warehouse

1. Look the shipment up in the warehouse database (warehouse-db) and note its last scan.
2. If the last scan is older than four hours, call the warehouse shift lead.
3. Tell the customer the new delivery window, in writing, before the old one ends.
4. Record what happened and the new window in the shipment's notes.
"""
COMMITS = [
    ("README.md", "# platform-api\n\nExports the invoices of the accounting database as CSV.\n", "docs: describe the tool"),
    ("export.py", TOOL, "feat: export invoices as CSV"),
    (".gitignore", "__pycache__/\n*.csv\n", "chore: ignore generated files"),
]


def git(repo, *args, when):
    env = {"PATH": os.environ.get("PATH", "/usr/bin:/bin"), "HOME": repo, "GIT_CONFIG_GLOBAL": os.devnull,
           "GIT_CONFIG_NOSYSTEM": "1", "GIT_AUTHOR_NAME": DEVELOPER[0], "GIT_AUTHOR_EMAIL": DEVELOPER[1],
           "GIT_COMMITTER_NAME": DEVELOPER[0], "GIT_COMMITTER_EMAIL": DEVELOPER[1],
           "GIT_AUTHOR_DATE": when, "GIT_COMMITTER_DATE": when}
    subprocess.run(["git", "-C", repo, *args], env=env, check=True, stdout=subprocess.DEVNULL)


def sql():
    rows = []
    for number, supplier, date, lines in INVOICES:
        net, tax = total(lines)
        rows.append("('%s', '%s', DATE '%s', %d, %d)" % (number, SUPPLIERS[supplier], date, net, tax))
    rows += ["('LL-2026-0301', 'Ledgerleaf Paper Co.', DATE '2026-08-12', 41200, 3296)",
             "('BD-2026-0954', 'Brightdesk Furniture', DATE '2026-07-02', 129000, 10320)"]
    return ("CREATE TABLE invoices (number text PRIMARY KEY, supplier text NOT NULL, issued date NOT NULL,\n"
            "  net_cents bigint NOT NULL, tax_cents bigint NOT NULL);\n"
            "INSERT INTO invoices VALUES\n  " + ",\n  ".join(rows) + ";\n")


def main(argv):
    ap = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    ap.add_argument("--out", required=True)
    ap.add_argument("--sql")
    ap.add_argument("--dry-run", action="store_true")
    args = ap.parse_args(argv)
    q4 = sum(sum(total(lines)) for _, _, date, lines in INVOICES if date >= "2026-10-01")
    files = ["%s/invoice-%s.pdf" % (FINANCE, n) for n, _, _, _ in INVOICES] + [FINANCE + "/price-list.csv",
             LEGAL + "/services-agreement.md", LEGAL + "/data-processing-annex.md",
             OPERATIONS + "/late-shipment.md"] + ["%s/%s" % (REPOSITORY, c[0]) for c in COMMITS]
    if args.dry_run:
        print("\n".join(os.path.join(args.out, f) for f in files))
        print("Q4 2026 total with sales tax: %s" % money(q4))
        return 0
    if os.path.exists(args.out):
        print("seed-folders: %s exists; the demo folders are written once, into a new directory" % args.out, file=sys.stderr)
        return 1
    for sub in (FINANCE, LEGAL, REPOSITORY, OPERATIONS):
        os.makedirs(os.path.join(args.out, sub))
    for number, supplier, date, lines in INVOICES:
        with open(os.path.join(args.out, FINANCE, "invoice-%s.pdf" % number), "wb") as f:
            f.write(pdf(invoice_text(number, supplier, date, lines)))
    with open(os.path.join(args.out, FINANCE, "price-list.csv"), "w") as f:
        f.write("item,unit_price_usd\nRecycled copy paper case,28.90\nArchive box,3.15\nMonitor arm,74.50\n")
    for sub, name, text in ((LEGAL, "services-agreement.md", AGREEMENT), (LEGAL, "data-processing-annex.md", ANNEX),
                            (OPERATIONS, "late-shipment.md", RUNBOOK)):
        with open(os.path.join(args.out, sub, name), "w") as f:
            f.write(text)
    repo = os.path.join(args.out, REPOSITORY)
    git(repo, "init", "-q", "-b", "main", when="2026-10-01T09:00:00Z")
    for i, (name, text, message) in enumerate(COMMITS):
        with open(os.path.join(repo, name), "w") as f:
            f.write(text)
        when = "2026-10-%02dT10:%02d:00Z" % (2 + i, 15 + i)
        git(repo, "add", name, when=when)
        git(repo, "commit", "-q", "-m", message, when=when)
    if args.sql:
        with open(args.sql, "w") as f:
            f.write(sql())
    print("seed-folders: %d files under %s; Q4 2026 total with sales tax: %s" % (len(files), args.out, money(q4)))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
