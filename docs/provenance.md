# Provenance

Where the files of this repository and the facts in them come from, and which
check holds what they say.

## Facts

1. The Modbus Application Protocol v1.1b3 ("AP" or "spec" in the comments) and
   the guide Modbus Messaging on TCP/IP are cited by section, with the names
   and values they define; what they ask stands in this project's own words.
   Neither document is in the repository.
2. The golden frames in `protocol/testdata/` are packed by hand from these two
   documents (`generate_vectors.py`) and compared byte for byte with what
   pymodbus encodes (`cross_check.py`, version in `requirements.txt`);
   `make cross-check` runs both. The codec is tested against the frames.
3. A fact about a device is one its bridge states: the M-TEC inverter in
   [go-mtec2mqtt](https://github.com/SukramJ/go-mtec2mqtt), the KEBA P40 in
   [go-keba2mqtt](https://github.com/SukramJ/go-keba2mqtt).

## Files

1. The second line of a file's head names the project's authors, those of
   [`AUTHORS`](../AUTHORS). A file with a portion of another project names it on
   the same line, with holder and licence:

   ```text
   // SPDX-License-Identifier: MIT
   // Copyright (C) 2026 The go-modbus Authors. Portions derived from <project>, Copyright <years> <holder>, <licence>.
   ```

   A portion is about five statements, members or table rows in the source's
   order that neither a protocol nor a required behaviour fixes; in doubt it is
   one. A test that names a project as where a value, a case or a behaviour is
   from has its notice too.
2. A file, or a connected part of it, that follows a source file function by
   function says so in a comment of its own:
   `// Structure: parallel to <path> (<project>) — <reason>.`
3. Comments and pages are in this project's own words. Another project is
   described, not judged. A comment or a page says what holds and why, without
   the number of a working paper.

## The check

`script/headercheck` holds the second part with the tests: the heads, the
notices in [THIRD-PARTY-NOTICES.md](../THIRD-PARTY-NOTICES.md), the labels, and
the lists beside it.

| File | Holds |
| --- | --- |
| `works.tsv` | the works with portions here: name, notice, licence, texts, and the expression a comment names it by |
| `unheaded.tsv` | the files without a head, the work they are of, and the reason |
| `decided.tsv` | the files that name a work and have no portion of it, with what was read |
| `labelled.tsv` | the files that may have the number of a working paper, with the reason |

It holds what a file says, not whether it says enough: a portion without a word
of it is found by comparing with the sources, which is a read.
