# reverseproxy
A reverse proxy for temporary use case.

# Install
Install by script:
```
curl -fsSL https://raw.githubusercontent.com/isayme/go-reverseproxy/refs/heads/master/install.sh | bash
```

Get binary for your os from [Relases](https://github.com/isayme/go-reverseproxy/releases).


# Usage
```
# -t target backend server URL
# --port / -p listen port (default 8080)
reverseproxy -t http://127.0.0.1:8888 -p 9090

# Header options are repeatable and applied to forwarded requests in the
# order they appear on the command line.
# --replace-header only changes a header when it already exists.
reverseproxy -t http://127.0.0.1:8888 \
  --set-header "X-Override:new" \
  --replace-header "X-Existing:new" \
  --add-header "X-Extra:value" \
  --remove-header "X-Debug-*"

# Use --debug to print the configured header rules.
reverseproxy -t http://127.0.0.1:8888 --debug \
  --set-header "X-Override:new"
```
