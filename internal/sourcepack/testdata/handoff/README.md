# Handoff test inputs

Four synthetic 96 × 96 grayscale JPEGs from the original fixture in `e54b8d8`. Each input pixel at linear offset `n` was `byte(n * seed)`, encoded with the Go standard library using default options. The seeds are Coast 9, Harbor 17, Port 5 and Quay 23. Go 1.26.6 and 1.27.5 produced these same bytes.

Keep these inputs fixed. Go 1.25.14 encoded Port differently from identical pixels. Its size and publisher checksum enter the metadata before Civic builds the ZIP. A fresh encoding would test the active Go encoder instead of reproducing the historical package.

The test still imports the JPEGs and synthesizes the publisher envelopes, replacement, exclusion, ZIP, manifest and receipt. It verifies the package against the store and checks the exact exported bytes against both original examples. No third-party archive material is involved.
