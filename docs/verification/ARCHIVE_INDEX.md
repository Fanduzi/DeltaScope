# Verification evidence archive index

The pre-pruning baseline is commit `3036bb52492750addde00f65e8baa713ae1dda45` (`3036bb52`).
The published tag `v0.515.0` preserves the identical pre-M1 verification tree.
Both refs support the same paths. Historical Markdown links to raw files or
artifact directories resolve at those refs, including links from the T06
closeout and historical decision records.

## Totals

Logical sizes are the sum of Git blob lengths for each path. The totals cover
tracked evidence and the two new Markdown documents.

| Snapshot | Files | Markdown files | Non-Markdown files | Logical bytes |
|---|---:|---:|---:|---:|
| Before pruning at `3036bb52` and `v0.515.0` | 38,202 | 370 | 37,832 | 786,467,287 |
| Removed from the current tree | 37,832 | 0 | 37,832 | 784,587,448 |
| Original Markdown retained | 370 | 370 | 0 | 1,879,839 |
| New policy README and archive index | 2 | 2 | 0 | 12,445 |
| After pruning and adding both documents | 372 | 372 | 0 | 1,892,284 |

## Historical directories

The table lists every top-level directory from the baseline in lexical order.
Replace `<path>` with the original path relative to the listed directory. To
list paths or extract an entire directory, replace `<dir>` with its name and
run these commands from the repository root.

```sh
git ls-tree -r --name-only 3036bb52 -- 'docs/verification/<dir>/'
evidence_dir=$(mktemp -d)
git archive 3036bb52 'docs/verification/<dir>' | tar -x -C "$evidence_dir"
```

| Directory | Retained `.md` files | Retained bytes | Pruned files | Pruned bytes | Pruned size | Retrieve one file |
|---|---:|---:|---:|---:|---:|---|
| `t05-a1` | 1 | 3,518 | 175 | 2,423,131 | 2.31 MiB | `git show 3036bb52:docs/verification/t05-a1/<path>` |
| `t05-a2` | 2 | 11,660 | 374 | 5,853,397 | 5.58 MiB | `git show 3036bb52:docs/verification/t05-a2/<path>` |
| `t05-a3` | 1 | 12,406 | 730 | 8,375,353 | 7.99 MiB | `git show 3036bb52:docs/verification/t05-a3/<path>` |
| `t05-a4` | 3 | 19,450 | 870 | 15,064,329 | 14.37 MiB | `git show 3036bb52:docs/verification/t05-a4/<path>` |
| `t05-a5` | 2 | 10,540 | 508 | 5,764,262 | 5.50 MiB | `git show 3036bb52:docs/verification/t05-a5/<path>` |
| `t05-a6` | 2 | 9,522 | 510 | 6,560,954 | 6.26 MiB | `git show 3036bb52:docs/verification/t05-a6/<path>` |
| `t05-a7` | 1 | 12,972 | 326 | 3,244,410 | 3.09 MiB | `git show 3036bb52:docs/verification/t05-a7/<path>` |
| `t05-a8` | 1 | 14,560 | 399 | 2,015,301 | 1.92 MiB | `git show 3036bb52:docs/verification/t05-a8/<path>` |
| `t06-a1` | 2 | 5,489 | 165 | 791,486 | 772.94 KiB | `git show 3036bb52:docs/verification/t06-a1/<path>` |
| `t06-a10` | 3 | 14,156 | 535 | 8,176,598 | 7.80 MiB | `git show 3036bb52:docs/verification/t06-a10/<path>` |
| `t06-a11` | 2 | 11,139 | 392 | 9,909,486 | 9.45 MiB | `git show 3036bb52:docs/verification/t06-a11/<path>` |
| `t06-a12` | 2 | 11,171 | 550 | 13,034,663 | 12.43 MiB | `git show 3036bb52:docs/verification/t06-a12/<path>` |
| `t06-a13` | 2 | 7,548 | 619 | 14,757,264 | 14.07 MiB | `git show 3036bb52:docs/verification/t06-a13/<path>` |
| `t06-a14` | 7 | 41,946 | 707 | 14,370,896 | 13.71 MiB | `git show 3036bb52:docs/verification/t06-a14/<path>` |
| `t06-a15` | 3 | 17,922 | 1,320 | 29,302,388 | 27.94 MiB | `git show 3036bb52:docs/verification/t06-a15/<path>` |
| `t06-a17` | 9 | 45,798 | 1,842 | 30,416,195 | 29.01 MiB | `git show 3036bb52:docs/verification/t06-a17/<path>` |
| `t06-a2` | 1 | 4,126 | 163 | 1,666,219 | 1.59 MiB | `git show 3036bb52:docs/verification/t06-a2/<path>` |
| `t06-a3` | 2 | 10,674 | 323 | 3,391,376 | 3.23 MiB | `git show 3036bb52:docs/verification/t06-a3/<path>` |
| `t06-a4` | 1 | 6,491 | 167 | 2,149,264 | 2.05 MiB | `git show 3036bb52:docs/verification/t06-a4/<path>` |
| `t06-a5` | 1 | 2,894 | 281 | 3,672,905 | 3.50 MiB | `git show 3036bb52:docs/verification/t06-a5/<path>` |
| `t06-a7` | 2 | 8,254 | 891 | 15,719,496 | 14.99 MiB | `git show 3036bb52:docs/verification/t06-a7/<path>` |
| `t06-a8` | 2 | 10,226 | 398 | 6,425,524 | 6.13 MiB | `git show 3036bb52:docs/verification/t06-a8/<path>` |
| `t06-a9` | 4 | 20,646 | 1,061 | 22,006,088 | 20.99 MiB | `git show 3036bb52:docs/verification/t06-a9/<path>` |
| `t07` | 4 | 16,951 | 3,561 | 79,437,697 | 75.76 MiB | `git show 3036bb52:docs/verification/t07/<path>` |
| `t08` | 8 | 36,969 | 2,855 | 78,412,527 | 74.78 MiB | `git show 3036bb52:docs/verification/t08/<path>` |
| `t09` | 7 | 25,324 | 279 | 58,651,762 | 55.93 MiB | `git show 3036bb52:docs/verification/t09/<path>` |
| `t10` | 23 | 96,136 | 354 | 78,830,842 | 75.18 MiB | `git show 3036bb52:docs/verification/t10/<path>` |
| `t11` | 14 | 59,719 | 362 | 18,132,462 | 17.29 MiB | `git show 3036bb52:docs/verification/t11/<path>` |
| `t12` | 2 | 9,206 | 92 | 4,118,015 | 3.93 MiB | `git show 3036bb52:docs/verification/t12/<path>` |
| `t12r1` | 1 | 5,970 | 82 | 4,091,759 | 3.90 MiB | `git show 3036bb52:docs/verification/t12r1/<path>` |
| `t12r2` | 1 | 9,405 | 82 | 4,094,942 | 3.91 MiB | `git show 3036bb52:docs/verification/t12r2/<path>` |
| `t12r2tail` | 1 | 5,800 | 431 | 8,691,515 | 8.29 MiB | `git show 3036bb52:docs/verification/t12r2tail/<path>` |
| `t12r2tail2` | 1 | 5,630 | 431 | 8,690,090 | 8.29 MiB | `git show 3036bb52:docs/verification/t12r2tail2/<path>` |
| `t13` | 1 | 5,439 | 465 | 9,055,048 | 8.64 MiB | `git show 3036bb52:docs/verification/t13/<path>` |
| `t13r1` | 1 | 7,675 | 501 | 9,636,059 | 9.19 MiB | `git show 3036bb52:docs/verification/t13r1/<path>` |
| `t13r2` | 1 | 10,510 | 496 | 9,676,299 | 9.23 MiB | `git show 3036bb52:docs/verification/t13r2/<path>` |
| `t13r3` | 2 | 15,055 | 528 | 9,987,865 | 9.53 MiB | `git show 3036bb52:docs/verification/t13r3/<path>` |
| `t14-partition-topology` | 13 | 62,346 | 3,131 | 62,955,510 | 60.04 MiB | `git show 3036bb52:docs/verification/t14-partition-topology/<path>` |
| `t15-table-options-online-ddl` | 6 | 15,581 | 1,298 | 26,423,037 | 25.20 MiB | `git show 3036bb52:docs/verification/t15-table-options-online-ddl/<path>` |
| `t16-lifecycle-temporary-conditional` | 6 | 15,796 | 126 | 6,650,686 | 6.34 MiB | `git show 3036bb52:docs/verification/t16-lifecycle-temporary-conditional/<path>` |
| `t17-database-schema-lifecycle` | 2 | 7,846 | 72 | 575,574 | 562.08 KiB | `git show 3036bb52:docs/verification/t17-database-schema-lifecycle/<path>` |
| `t17-database-schema-lifecycle-r1` | 3 | 13,761 | 382 | 2,282,088 | 2.18 MiB | `git show 3036bb52:docs/verification/t17-database-schema-lifecycle-r1/<path>` |
| `t17-database-schema-lifecycle-r1-tail` | 4 | 13,855 | 406 | 3,190,292 | 3.04 MiB | `git show 3036bb52:docs/verification/t17-database-schema-lifecycle-r1-tail/<path>` |
| `t18-view-lifecycle` | 93 | 75,162 | 6,380 | 53,018,841 | 50.56 MiB | `git show 3036bb52:docs/verification/t18-view-lifecycle/<path>` |
| `t19-tidb-ttl-lifecycle` | 6 | 7,204 | 190 | 492,909 | 481.36 KiB | `git show 3036bb52:docs/verification/t19-tidb-ttl-lifecycle/<path>` |
| `t20-tidb-placement-lifecycle` | 11 | 61,225 | 1,450 | 15,416,052 | 14.70 MiB | `git show 3036bb52:docs/verification/t20-tidb-placement-lifecycle/<path>` |
| `t22` | 1 | 13,158 | 143 | 1,431,889 | 1.37 MiB | `git show 3036bb52:docs/verification/t22/<path>` |
| `t23-isolated-lifecycle` | 2 | 5,502 | 7 | 24,219 | 23.65 KiB | `git show 3036bb52:docs/verification/t23-isolated-lifecycle/<path>` |
| `t23-physical-layout` | 1 | 3,051 | 243 | 4,312,899 | 4.11 MiB | `git show 3036bb52:docs/verification/t23-physical-layout/<path>` |
| `t23s-native-specials` | 2 | 7,536 | 59 | 736,057 | 718.81 KiB | `git show 3036bb52:docs/verification/t23s-native-specials/<path>` |
| `t24-native-inputs` | 8 | 34,896 | 2 | 4,756 | 4.64 KiB | `git show 3036bb52:docs/verification/t24-native-inputs/<path>` |
| `t25-native-inputs` | 2 | 29,533 | 6 | 5,405 | 5.28 KiB | `git show 3036bb52:docs/verification/t25-native-inputs/<path>` |
| `t26-provider-01` | 2 | 8,677 | 5 | 7,624 | 7.45 KiB | `git show 3036bb52:docs/verification/t26-provider-01/<path>` |
| `t26-r1` | 5 | 34,548 | 2 | 39,563 | 38.64 KiB | `git show 3036bb52:docs/verification/t26-r1/<path>` |
| `t26-r2` | 8 | 59,995 | 0 | 0 | 0.00 KiB | `git show 3036bb52:docs/verification/t26-r2/<path>` |
| `t26-r6` | 2 | 7,860 | 10 | 18,835 | 18.39 KiB | `git show 3036bb52:docs/verification/t26-r6/<path>` |
| `t26-semantics-01` | 8 | 71,123 | 0 | 0 | 0.00 KiB | `git show 3036bb52:docs/verification/t26-semantics-01/<path>` |
| `t26-server-alter-contract-01` | 14 | 102,346 | 1 | 1,446 | 1.41 KiB | `git show 3036bb52:docs/verification/t26-server-alter-contract-01/<path>` |
| `t26-server-alter-execution-01` | 1 | 17,032 | 0 | 0 | 0.00 KiB | `git show 3036bb52:docs/verification/t26-server-alter-execution-01/<path>` |
| `t26-server-alter-native-oracle-01` | 10 | 22,436 | 83 | 283,288 | 276.65 KiB | `git show 3036bb52:docs/verification/t26-server-alter-native-oracle-01/<path>` |
| `t26-server-create-contract-01` | 2 | 44,679 | 0 | 0 | 0.00 KiB | `git show 3036bb52:docs/verification/t26-server-create-contract-01/<path>` |
| `t26-server-create-execution-01` | 2 | 26,407 | 0 | 0 | 0.00 KiB | `git show 3036bb52:docs/verification/t26-server-create-execution-01/<path>` |
| `t26-server-drop-01` | 3 | 11,266 | 9 | 115,894 | 113.18 KiB | `git show 3036bb52:docs/verification/t26-server-drop-01/<path>` |
| `t26-server-drop-execution-01` | 1 | 5,045 | 0 | 0 | 0.00 KiB | `git show 3036bb52:docs/verification/t26-server-drop-execution-01/<path>` |
| `t26-server-drop-premise-01` | 5 | 58,914 | 0 | 0 | 0.00 KiB | `git show 3036bb52:docs/verification/t26-server-drop-premise-01/<path>` |
| `t26-srs-drop-contract-01` | 2 | 128,377 | 0 | 0 | 0.00 KiB | `git show 3036bb52:docs/verification/t26-srs-drop-contract-01/<path>` |
| `t26-srs-drop-execution-01` | 1 | 25,792 | 0 | 0 | 0.00 KiB | `git show 3036bb52:docs/verification/t26-srs-drop-execution-01/<path>` |
| `t26-srs-drop-ordered-publication-contract-01` | 2 | 50,004 | 0 | 0 | 0.00 KiB | `git show 3036bb52:docs/verification/t26-srs-drop-ordered-publication-contract-01/<path>` |
| `t26-srs-drop-ordered-publication-execution-01` | 1 | 36,811 | 0 | 0 | 0.00 KiB | `git show 3036bb52:docs/verification/t26-srs-drop-ordered-publication-execution-01/<path>` |
| `t26-srs-drop-privilege-contract-01` | 2 | 61,321 | 0 | 0 | 0.00 KiB | `git show 3036bb52:docs/verification/t26-srs-drop-privilege-contract-01/<path>` |
| `t26-srs-drop-privilege-execution-01` | 1 | 29,427 | 0 | 0 | 0.00 KiB | `git show 3036bb52:docs/verification/t26-srs-drop-privilege-execution-01/<path>` |
| `t26-srs-drop-proven-absent-contract-01` | 2 | 30,519 | 0 | 0 | 0.00 KiB | `git show 3036bb52:docs/verification/t26-srs-drop-proven-absent-contract-01/<path>` |
| `t26-srs-drop-proven-absent-execution-01` | 1 | 22,393 | 0 | 0 | 0.00 KiB | `git show 3036bb52:docs/verification/t26-srs-drop-proven-absent-execution-01/<path>` |
| `t26-srs-version-applicability-01` | 12 | 35,518 | 2 | 2,717 | 2.65 KiB | `git show 3036bb52:docs/verification/t26-srs-version-applicability-01/<path>` |
