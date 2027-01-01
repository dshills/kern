# Pinned Unicode Data and Table Generator (`extras/unicode`)

This directory holds the pinned Unicode Character Database (UCD) provenance,
license, vendored source tables, deterministic table generator, and independent
conformance harness for [`std/unicode.kern`](../../std/unicode.kern).

## Provenance and License

- **Unicode Standard version:** `17.0.0`
- **Upstream base URL:** `https://www.unicode.org/Public/17.0.0/ucd/`
- **License:** Unicode License V3 (`Unicode-3.0`), verbatim copy in
  [`UNICODE-LICENSE.txt`](UNICODE-LICENSE.txt)
- **Checksums:** pinned SHA-256 hashes and exact byte sizes in
  [`ucd-manifest.json`](ucd-manifest.json)

The three source files required for offline table regeneration are vendored
under `extras/unicode/ucd/`:

- `UnicodeData.txt` — canonical combining classes and canonical/compatibility
  decompositions
- `CompositionExclusions.txt` — script-specific and post-composition-version
  composition exclusions
- `CaseFolding.txt` — default full case folding (`C` + `F` statuses)

Two larger official UCD verification files are also pinned by URL and SHA-256
in `ucd-manifest.json` (`DerivedNormalizationProps.txt` and
`NormalizationTest.txt`) and can be fetched on demand with `--fetch` for full
cross-checking and conformance testing.

## Regenerating and Checking Tables

Verify that `std/unicode.kern` matches the pinned UCD data offline:

```sh
python3 extras/unicode/gen.py --check
```

Regenerate the generated table section in `std/unicode.kern`:

```sh
python3 extras/unicode/gen.py
```

Fetch optional UCD verification files and verify `Full_Composition_Exclusion`
against `DerivedNormalizationProps.txt`:

```sh
python3 extras/unicode/gen.py --fetch --check
```

## Independent Conformance Verification

Run the independent conformance suite against official Unicode 17.0.0
`NormalizationTest.txt` and Python's `unicodedata` / `str.casefold()`:

```sh
python3 extras/unicode/verify_conformance.py --ucd-dir /path/to/ucd
```
