# Pass pixels to cjpeg through WASI stdin and stdout

The Go wrapper decodes every input itself, so it already holds the pixels in memory. We write a binary PPM or PGM to the cjpeg module's stdin and read the JPEG from its stdout, and mount no host directories into the sandbox. This removes guest path mapping, Windows path handling and temporary-directory cleanup, and the module can see no files at all. We accept holding the whole image in memory (about 72 MB of pixels for a 24 MP image). The final write to the destination is still a host-side temporary file and rename.

## Considered Options

- **Temporary directory mounted into the sandbox** (the original plan, and picrunch's pattern): lower peak memory, but needs mounts, guest paths, cleanup on failure and Windows path testing. picrunch needs mounts because it passes file paths to tools that read files; this tool owns the bytes.
