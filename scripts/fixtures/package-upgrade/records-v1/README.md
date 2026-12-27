# records-v1: package-record format fixture (schema v1)

The grammar defines the v1 package-record schema parsed by `check-records-v1.py`.
The shipped maintainer scripts write exactly these forms:
- `/run/olivares.pkg-phases`: one v1 line per script run, in the fixed key order.
- `/run/olivares.pkg-{upgrade-state,deconfigured,pending}`: key=value records.
- `/run/olivares.pkg-replaced`: the RPM `%pre` of a package that replaces another package of the family records the
  service's state before the replacement (`stage=preinstall`: enabled, active, linger); its `%post` writes it again
  (`stage=postinstall`) with the account flags and the manifest it placed, for the `%posttrans` (`script=posttrans`
  in pkg-phases), which restores them once the replaced package is erased.
- `/run/olivares.pkg-erased`: the RPM `%preun` of an erase records the service's state before it stops it (enabled,
  active, linger), for its `%postun`, which restores it when another package of the family still provides the unit.
- `/var/lib/olivares-package/install-state`: a key=value record.
- `/var/lib/olivares-package/removed-state`: the Debian `prerm remove` records the service's state before it stops it (enabled,
  active), for the `postinst` of the next install, which puts a disabled service back as it was. It outlives the boot; the
  install consumes it and the purge deletes it.

Each record begins with its `schema=` line and the common fields.

- `valid/`: one example of each line and record. `valid/pkg-phases` holds the longest line the grammar allows (506 bytes
  with its newline, under 512). `valid/pending.max.record` holds the longest pending record (614 bytes, under 1024). Also
  valid: the short forms a writer uses past a bound, `v1 <UTC> script=<name> result=record-too-large` and
  `schema=...` followed by `result=record-too-large`.
- `negative/`: an unknown schema or line version, an oversized record or line, `boot=unknown`, a missing field, and a key out
  of order. `check-records-v1.py` exits 0 on `valid/*` and 1 on each negative.
- `boot=unknown` is well-formed, and the scripts write it when /proc cannot be read, but it is never evidence. The checker
  refuses it unless `--grammar` is given, which the script-level tests use for what the scripts write.
- v1 result values: `ok`, `refused:<code>`, `record-too-large`, `record-not-written:<name>`, and `old-manifest-unread` (a
  bounded read of an older package's manifest did not finish, or found no regular file).

Consumer package-upgrade tests read this directory.
