# testdata

Sample output that the `sources` parsers are tested on.

These files were written by hand in the formats `lsblk`, `smartctl`,
`zpool status` and `/proc/diskstats` produce. They aren't captured from a
real NAS yet. When output from a real machine differs, replace the file with
the real capture and fix the parser.

To capture from a TrueNAS shell:

```sh
cat /proc/diskstats > diskstats
lsblk --json --list --output NAME,PKNAME,TYPE,SERIAL > lsblk.json
smartctl --nocheck=standby --json --attributes /dev/sda > smartctl-sata.json
zpool status -LP > zpool-status-online.txt
```

Replace serial numbers with made-up ones before committing.
