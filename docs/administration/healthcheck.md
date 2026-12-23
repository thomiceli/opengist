# Healthcheck

A healthcheck is a simple HTTP GET request to the `/healthcheck` endpoint. It returns a `200 OK` response if the server is healthy.

## Example

```shell
curl http://localhost:6157/healthcheck
```

```json
{"database":"ok","opengist":"ok","time":"2024-01-04T05:18:33+01:00"}
```

## `HEAD /healthcheck`

A `HEAD` request to `/healthcheck` returns the same status code as the `GET`
request above, but without a body. This is handy for uptime monitors and load
balancers that probe the endpoint with `curl -I`:

```shell
curl -I http://localhost:6157/healthcheck
```

## Docker

The Docker image has a built-in healthcheck that calls `/healthcheck` on the port set by `OG_HTTP_PORT` (`6157` by
default). If you change the HTTP port in a config file instead, override the healthcheck in your `docker-compose.yml`:

```yml
services:
  opengist:
    # ...
    healthcheck:
      test: ["CMD-SHELL", "curl -f http://localhost:8080/healthcheck || exit 1"]
```
