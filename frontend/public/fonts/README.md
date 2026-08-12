# Fonts

Two variable faces, self-hosted so there is no third-party request on the critical
path and no flash of unstyled text from a CDN round-trip.

```
GeneralSans-Variable.woff2     display + UI, weights 400–600
JetBrainsMono-Variable.woff2   numerals + telemetry, weights 400–500
```

**Neither file is in the repo.** They are licensed downloads, not redistributable
here:

- General Sans — https://www.fontshare.com/fonts/general-sans (free, ITF licence)
- JetBrains Mono — https://www.jetbrains.com/lp/mono/ (OFL)

Drop the `.woff2` files in this directory with exactly the names above. The
`@font-face` rules in `src/styles/theme.css` already point at them.

Until they are present the fallback stack renders — `system-ui` for UI and
`ui-monospace` for numerals — so nothing breaks, but the interface will not look
like the design. The monospaced fallback matters more than it sounds: telemetry
values update several times a second, and in a proportional face the digits
visibly jitter as they change.
