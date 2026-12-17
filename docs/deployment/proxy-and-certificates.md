# HTTP Proxies and Private Certificates

How to run m9m where outbound traffic goes through a corporate proxy, or where internal services use certificates from a private CA.

m9m has no proxy or CA settings of its own. Its HTTP clients use Go's defaults, which read the standard environment variables. Set them on the m9m process and restart it: Go reads them once.

## Proxy

```bash
export HTTPS_PROXY=http://proxy.corp.example:3128
export HTTP_PROXY=http://proxy.corp.example:3128
export NO_PROXY=.corp.example,10.0.0.0/8,elasticsearch
m9m serve
```

| Variable | Used for |
|----------|----------|
| `HTTPS_PROXY` | Requests to `https://` URLs |
| `HTTP_PROXY` | Requests to `http://` URLs |
| `NO_PROXY` | Hosts to reach directly, separated by commas |

The lowercase names work too. The proxy URL can be `http://`, `https://` or `socks5://`, and can hold credentials (`http://user:password@proxy.corp.example:3128`).

Entries in `NO_PROXY` can be:

- `api.corp.example`: this host and its subdomains
- `.corp.example`: subdomains only
- `10.1.2.3` or `10.0.0.0/8`: an IP address or range. It matches only when the URL holds an IP address, not a name that resolves to one.
- `*`: everything, which turns the proxy off

`localhost` and loopback addresses never go through the proxy.

## Private CA

On Linux, point `SSL_CERT_FILE` at a PEM file with your CA certificate:

```bash
export SSL_CERT_FILE=/etc/m9m/ca/corp-ca.pem
m9m serve
```

`SSL_CERT_FILE` replaces the system's bundle file, but Go still reads the certificates in `/etc/ssl/certs`. On Alpine and Debian, that folder also holds the public CAs, so they stay trusted. If public sites stop working, add your CA to a copy of the system bundle and use that file.

On macOS and Windows, m9m ignores `SSL_CERT_FILE`. Add the CA to the system's trust store.

A proxy that decrypts HTTPS traffic signs it with its own CA. Add that CA the same way, or requests fail with `x509: certificate signed by unknown authority`.

### Docker

Mount the CA and set the variables:

```bash
docker run -p 8080:8080 \
  -v /etc/m9m/ca/corp-ca.pem:/etc/m9m/ca/corp-ca.pem:ro \
  -e SSL_CERT_FILE=/etc/m9m/ca/corp-ca.pem \
  -e HTTPS_PROXY=http://proxy.corp.example:3128 \
  -e NO_PROXY=.corp.example \
  ghcr.io/neul-labs/m9m:latest
```

Or add the CA to an image of your own. No variable is needed then:

```dockerfile
FROM ghcr.io/neul-labs/m9m:latest
USER root
COPY corp-ca.pem /usr/local/share/ca-certificates/corp-ca.crt
RUN update-ca-certificates
USER n8n
```

### Kubernetes

Keep the CA in a ConfigMap:

```bash
kubectl create configmap corp-ca -n m9m --from-file=corp-ca.pem
```

Then add these to the m9m container in [`deploy/kubernetes.yaml`](../../deploy/kubernetes.yaml):

```yaml
spec:
  containers:
    - name: m9m
      env:
        - name: HTTPS_PROXY
          value: http://proxy.corp.example:3128
        - name: NO_PROXY
          value: .svc,.cluster.local,.corp.example
        - name: SSL_CERT_FILE
          value: /etc/m9m/ca/corp-ca.pem
      volumeMounts:
        - name: corp-ca
          mountPath: /etc/m9m/ca
          readOnly: true
  volumes:
    - name: corp-ca
      configMap:
        name: corp-ca
```

The `NetworkPolicy` in that file only allows port 443 to public addresses. If your proxy has a private address or another port, add an egress rule for it:

```yaml
- to:
    - ipBlock:
        cidr: 10.20.0.5/32
  ports:
    - protocol: TCP
      port: 3128
```

## Internal hosts in the HTTP Request node

The HTTP Request node refuses private, loopback and link-local addresses, whatever the proxy settings are. The error starts with `SSRF protection:`. To call an internal API, set `allowInternalRequests` to `true` in that node's parameters. This turns the check off for the whole node, so don't build its URL from untrusted input.

m9m looks up the host name itself for this check, even when the proxy makes the connection. If only the proxy can resolve public names, the request still goes through, with a `Could not resolve hostname` warning in the log.

## What does not use the proxy

Every node that calls an HTTP API follows the settings above, including the AWS, Azure and Google Cloud nodes. The Elasticsearch, MongoDB and Redis nodes use HTTP too, so list their internal hosts in `NO_PROXY`.

These connect directly, so your firewall has to allow them:

- The Send Email node (SMTP)
- PostgreSQL, for both storage and the node, and the MySQL node

Commands run by the Execute Command node get the proxy and CA variables only when sandboxing is off. In the sandbox, set them in the node's `env` parameter. Python code gets them, but some Python libraries use their own CA setting, such as `REQUESTS_CA_BUNDLE`.

## Check the setup

Save this as `check.json`, with a URL that needs the proxy or the CA:

```json
{
  "name": "Connection check",
  "nodes": [
    {
      "id": "1",
      "name": "Request",
      "type": "n8n-nodes-base.httpRequest",
      "typeVersion": 1,
      "position": [0, 0],
      "parameters": { "url": "https://example.com/", "method": "GET" }
    }
  ],
  "connections": {}
}
```

```bash
m9m exec check.json
```

The proxy's log should show the request. If it fails:

| Error | Cause |
|-------|-------|
| `x509: certificate signed by unknown authority` | The CA is missing, or `SSL_CERT_FILE` points at the wrong file |
| `proxyconnect tcp` | m9m can't reach the proxy |
| `Proxy Authentication Required` | The proxy needs credentials in its URL |
| `SSRF protection` | The host is internal; see [above](#internal-hosts-in-the-http-request-node) |
