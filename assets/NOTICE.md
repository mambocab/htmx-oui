# Third-party notices

htmx-oui embeds and serves the third-party material below. Each entry gives the license and
the copyright line from the package's license file. Exact versions: `upstream/VERSIONS.json`,
`vendor/VERSIONS.json` and `reference/package-lock.json`.

## OpenUI

`@openuidev/react-ui`, `@openuidev/react-lang`, `@openuidev/lang-core`,
`@openuidev/react-components`: MIT License, Copyright (c) 2011-2024 Thesys Inc.

Generated from these packages: the stylesheet `upstream/openui.css`, the library specs
`upstream/library-*.json`, the prompt options and prompts `upstream/prompt-*`, the default
theme tokens `upstream/theme.json`, the chart
components in `js/charts-src` (bundled into `js/charts.js`) and the text pipeline bundle
`js/ssr.js`. The language spec and conformance fixtures under `testdata/upstream-spec` come
from github.com/thesysdev/openui.

## vendor/

- htmx (`htmx.min.js`): Zero-Clause BSD; the license has no copyright line.
- htmx SSE extension (`htmx-ext-sse.min.js`): Zero-Clause BSD, Copyright (c) 2023, Alexander
  Petros.
- idiomorph (`idiomorph-ext.min.js`): Zero-Clause BSD; the license has no copyright line.
- Chart.js (`chart.umd.min.js`): MIT License, Copyright (c) 2014-2024 Chart.js Contributors.
  It bundles @kurkle/color: MIT License, Copyright (c) 2018-2024 Jukka Kurkela.
- d3 (`d3.min.js`, the full d3 bundle with d3-zoom, d3-brush, d3-drag, d3-force,
  d3-hierarchy, d3-geo and the rest): ISC License, Copyright 2010-2026 Mike Bostock. The
  license text:

  > Permission to use, copy, modify, and/or distribute this software for any purpose with or
  > without fee is hereby granted, provided that the above copyright notice and this
  > permission notice appear in all copies.
  >
  > THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES WITH REGARD TO
  > THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS. IN NO EVENT
  > SHALL THE AUTHOR BE LIABLE FOR ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR
  > ANY DAMAGES WHATSOEVER RESULTING FROM LOSS OF USE, DATA OR PROFITS, WHETHER IN AN ACTION OF
  > CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING OUT OF OR IN CONNECTION WITH THE USE
  > OR PERFORMANCE OF THIS SOFTWARE.

  The minified file also keeps its own copyright line at the top.

## js/charts.js

Besides upstream's chart components:

- d3-array, d3-color, d3-format, d3-interpolate, d3-path, d3-scale, d3-selection, d3-shape,
  d3-time, d3-time-format: ISC License, Copyright 2010-2026 Mike Bostock (d3-path: 2015-2026).
- @floating-ui/core, @floating-ui/dom, @floating-ui/utils: MIT License, Copyright (c)
  2021-present Floating UI contributors.
- clsx (copied into `js/charts-src/lib/clsx.js`): MIT License, Copyright (c) Luke Edwards.
- Radix UI primitives `@radix-ui/react-tooltip`, `react-slot` and `react-separator` (ported
  to `js/charts-src/lib/radix-tooltip.js`, `radix-slot.js`, `radix-separator.js`): MIT
  License, Copyright (c) 2022 WorkOS.
- zustand (its vanilla store and selector hook, ported to `js/charts-src/lib/zustand.js`): MIT
  License, Copyright (c) 2019 Paul Henschel.
- @floating-ui/react-dom (its `useFloating` hook and its fork of fast-deep-equal, ported to
  `js/charts-src/lib/floating.js`): MIT License, Copyright (c) 2021-present Floating UI
  contributors.
- lucide-react icons (four, in `js/charts-src/lib/lucide.js`): ISC License, Copyright (c) for
  portions of Lucide are held by Cole Bemis 2013-2023 as part of Feather (MIT); all other
  copyright (c) for Lucide is held by Lucide Contributors 2025.

## upstream/lucide.json

The icon markup lucide-react renders: ISC License, Lucide (copyright as above).

## js/ssr.js

Besides OpenUI and lucide-react (above), it bundles:

- React, React DOM: MIT License, Copyright (c) Meta Platforms, Inc. and affiliates.
- react-markdown: MIT License, Copyright (c) Espen Hovlandsdal.
- react-syntax-highlighter: MIT License, Copyright (c) 2019 Conor Hastings.
- refractor: MIT License, Copyright (c) Titus Wormer, Copyright (c) Lea Verou (Prism grammars).
- highlight.js: BSD-3-Clause License, Copyright (c) 2006, Ivan Sagalaev. lowlight: MIT
  License, Copyright (c) Titus Wormer.
- KaTeX: MIT License, Copyright (c) 2013-2020 Khan Academy and other contributors.
- rehype-katex, remark-math: MIT License, Junyoung Choi and Titus Wormer (no license file in
  the package).
- unified, remark-parse, remark-rehype, remark-gfm, remark-breaks, micromark and its
  extensions, the mdast-util-*, hast-util-*, unist-util-* and vfile packages, hastscript,
  property-information, and the small helpers they use (bail, ccount, character-entities,
  comma-separated-tokens, devlop, trough, zwitch and others): MIT License, Copyright (c) Titus
  Wormer.
- hast-util-from-html-isomorphic: MIT License, Copyright (c) 2023 Remco Haszing.
- parse5: MIT License, Copyright (c) 2013-2019 Ivan Nikulin.
- entities: BSD-2-Clause License, Copyright (c) Felix Böhm.
- Radix UI primitives (`@radix-ui/react-*`, `@radix-ui/utils`): MIT License, Copyright (c)
  2022 WorkOS.
- @floating-ui/core, dom, react-dom, utils: MIT License, Copyright (c) 2021-present Floating
  UI contributors.
- zod: MIT License, Copyright (c) 2025 Colin McDonnell.
- @babel/runtime: MIT License, Copyright (c) 2014-present Sebastian McKenzie and other
  contributors.
- @ungap/structured-clone: ISC License, Copyright (c) 2021, Andrea Giammarchi.
- clsx: MIT License, Copyright (c) Luke Edwards.
- escape-string-regexp, is-plain-obj: MIT License, Copyright (c) Sindre Sorhus.
- extend: MIT License, Copyright (c) 2014 Stefan Thomas.
- format: MIT License, Sami Samhuri (no license file in the package).
- inline-style-parser: MIT License, Copyright (c) 2012 TJ Holowaychuk.
- style-to-object: MIT License, Copyright (c) 2017 Menglin "Mark" Xu.

The full list of packages in `js/ssr.js`, with versions: run
`META=1 node scripts/build-ssr.mjs /tmp/ssr.js` in `reference/` and read the inputs of
`/tmp/ssr.js.meta.json`.
