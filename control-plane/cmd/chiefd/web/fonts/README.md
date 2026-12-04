# Bundled fonts

The page serves these files from the chiefd binary itself, so the loopback
page loads its faces with no request off `127.0.0.1`.

| File | Family | Version | Source release | License |
| --- | --- | --- | --- | --- |
| `inter-regular.woff2` | Inter | 4.1 | <https://github.com/rsms/inter/releases/download/v4.1/Inter-4.1.zip> (`web/Inter-Regular.woff2`) | SIL OFL 1.1 |
| `inter-bold.woff2` | Inter | 4.1 | <https://github.com/rsms/inter/releases/download/v4.1/Inter-4.1.zip> (`web/Inter-Bold.woff2`) | SIL OFL 1.1 |
| `jetbrains-mono-regular.woff2` | JetBrains Mono | 2.304 | <https://github.com/JetBrains/JetBrainsMono/releases/download/v2.304/JetBrainsMono-2.304.zip> (`fonts/webfonts/JetBrainsMono-Regular.woff2`) | SIL OFL 1.1 |
| `jetbrains-mono-bold.woff2` | JetBrains Mono | 2.304 | <https://github.com/JetBrains/JetBrainsMono/releases/download/v2.304/JetBrainsMono-2.304.zip> (`fonts/webfonts/JetBrainsMono-Bold.woff2`) | SIL OFL 1.1 |
| `fraunces-latin.woff2` | Fraunces | v38 (variable, wght 500–600) | <https://fonts.gstatic.com/s/fraunces/v38/6NU78FyLNQOQZAnv9bYEvDiIdE9Ea92uemAk_WBq8U_9v0c2Wa0KxC9TeA.woff2> (retrieved 2026-12-03; latin subset) | SIL OFL 1.1 |
| `space-grotesk-latin.woff2` | Space Grotesk | v22 (variable, wght 500–700) | <https://fonts.gstatic.com/s/spacegrotesk/v22/V8mDoQDjQSkFtoMM3T6r8E7mPbF4Cw.woff2> (retrieved 2026-12-03; latin subset) | SIL OFL 1.1 |
| `ibm-plex-mono-regular.woff2` | IBM Plex Mono | v23 (400) | <https://fonts.gstatic.com/s/ibmplexmono/v23/-F63fjptAgt5VM-kVkqdyU8n1i8q1w.woff2> (retrieved 2026-12-03; latin subset) | SIL OFL 1.1 |
| `ibm-plex-mono-medium.woff2` | IBM Plex Mono | v23 (500) | <https://fonts.gstatic.com/s/ibmplexmono/v23/-F6qfjptAgt5VM-kVkqdyU8n3twJwlBFgg.woff2> (retrieved 2026-12-03; latin subset) | SIL OFL 1.1 |

The Inter and JetBrains Mono files come from the full-family release zips
above. The four CDT-715-C1 files are Google Fonts latin subsets served by
`fonts.gstatic.com` (versions v38, v22, v23); each carries its
`<basename>.OFL.txt` licence text beside it.

Every family is licensed under the SIL Open Font License, Version 1.1
(<https://openfontlicense.org>). This file records provenance only:
chiefd serves the woff2 files and never this README.
