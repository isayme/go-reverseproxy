# Header manipulation flags

## Listen port
- `--port` / `-p` configures the listen port; default is `8080`.

## Parameter parsing
- CLI flags are parsed with `spf13/pflag`, then bound and read through `spf13/viper`.

## Requirements
- `--set-header HeaderName:HeaderValue`: override an existing request header or add it if absent.
- `--replace-header HeaderName:HeaderValue`: override an existing request header only; no-op if absent.
- `--add-header HeaderName:HeaderValue`: append a value to a request header.
- `--remove-header HeaderName`: remove matching request headers; `HeaderName` supports glob matching.
- All three flags are repeatable.

## Decisions
- Flags modify headers forwarded to the backend request, not the response returned to the client.
- Header names are matched case-insensitively for `--remove-header`; values and names are trimmed of surrounding whitespace.
- Rules are applied in the order they appear on the command line.
- `Host` is mapped to `http.Request.Host` instead of `http.Request.Header`, because Go's HTTP transport ignores `Header["Host"]`.
- Invalid header formats and invalid glob patterns fail fast during flag parsing.
