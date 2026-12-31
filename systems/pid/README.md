# pid — identifier handling library

Shared library for working with [Digital Object Identifiers (DOIs)][doi] and
[Research Organization Registry (ROR)][ror] identifiers across the Nexus
systems. Every system that touches either should use this library instead of
ad-hoc string handling.

[doi]: https://doi.org/10.5281/zenodo.3532593
[ror]: https://ror.readme.io/docs/identifier

## Design

The library is built around a small set of falsehoods programmers tend to make
about DOIs (see [Falsehoods Programmers Believe About DOIs][falsehoods]).

[falsehoods]: ../../falsehoods-programmers-believe-about-dois.md

### Core rules

1. **Store DOIs as opaque strings** — never parse or validate their structure.
2. **Normalise DOIs to lowercase** before comparing or storing (falsehood 7).
3. **Never rely on the DOI prefix** to determine ownership or publisher (falsehood 2).
4. **Parse URLs to extract the logical DOI** before comparison (falsehood 8).
5. **Render DOIs with `https://doi.org/`** only (falsehood 6).
6. **DOIs may contain any printable Unicode** — be liberal in what you accept.
7. **Prefix length is unbounded** — do not add numeric limits (falsehood 12).

## API

| Function | Purpose |
|---|---|
| [`Normalize`](https://pkg.go.dev/github.com/nexus/pid#Normalize) | Lower-case a DOI string for comparison or storage. |
| [`Extract`](https://pkg.go.dev/github.com/nexus/pid#Extract) | Pull a DOI out of a URL, text fragment, or plain string. |
| [`IsValid`](https://pkg.go.dev/github.com/nexus/pid#IsValid) | Rough validity check — does the string look like a DOI? |
| [`RenderURL`](https://pkg.go.dev/github.com/nexus/pid#RenderURL) | Produce a displayable `https://doi.org/<doi>` URL. |
| [`FromHandleURL`](https://pkg.go.dev/github.com/nexus/pid#FromHandleURL) | Parse a Handle proxy URL and return the logical DOI. |
| [`FromResolverURL`](https://pkg.go.dev/github.com/nexus/pid#FromResolverURL) | Parse a resolver URL (doi.org, dx.doi.org, etc.) and return the DOI. |
| [`ResolveURL`](https://pkg.go.dev/github.com/nexus/pid#ResolveURL) | Build a resolver URL for a given DOI. |
| [`IsValidROR`](https://pkg.go.dev/github.com/nexus/pid#IsValidROR) | Check a ROR unique string — pattern plus the generator's checksum. |
| [`NormalizeRORURL`](https://pkg.go.dev/github.com/nexus/pid#NormalizeRORURL) | Render the preferred `https://ror.org/<id>` form from any accepted ROR input. |

## Example

```go
import "github.com/nexus/pid"

// Normalise for comparison
a := pid.Normalize("10.1016/J.CHROMA.2008.01.017")
b := pid.Normalize("10.1016/j.chroma.2008.01.017")
// a == b  (both lowercased)

// Extract DOI from a resolver URL
doi, err := pid.FromResolverURL("https://dx.doi.org/10.5555/abc")
// doi == "10.5555/abc"

// Render for display
url := pid.RenderURL("10.5555/xyz")
// url == "https://doi.org/10.5555/xyz"

// ROR identifier: any accepted form renders to the preferred URL
ror, err := pid.NormalizeRORURL("ror.org/02mhbdp94")
// ror == "https://ror.org/02mhbdp94"
```
