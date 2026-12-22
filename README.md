
# Airport Lookup

This project is a practical demonstration of how to build applications with [Tarmac](http://github.com/tarmac-project/tarmac). It's a hands-on guide that shows you how to leverage Tarmac's unique features to create efficient and scalable distributed systems.

Tarmac is a unique approach to building distributed systems. It is an application framework that lets you create your application as a set of serverless-like functions.

Unlike traditional serverless functions, where you would deploy each function into a serverless platform, Tarmac offers a more efficient approach. With Tarmac, you can compose your functions into a single monolithic application instance or a set of microservices, enhancing your system's scalability and efficiency.

Tarmac lets you create small, testable logic, handles non-functional requirements, and enables you to run them where and how you see fit.

## Airport Lookup API

Five Go modules compile to WebAssembly guests. Each uses the standalone
[Go SDK](https://github.com/tarmac-project/sdk) and imports only the capabilities
it needs. The data guests share a SQL helper and the loader uses the local CSV
parser. Their relative module replacements require the complete repository.

| Guest | Role |
|---|---|
| `handlers/lookup` | Reads Redis first, then queries MySQL and caches the result. |
| `data/init` | Creates the airports table and calls seed at startup. |
| `data/seed` | Upserts 20 US airports at startup and hourly. |
| `data/load` | Calls fetch, parses CSV and upserts airport records. |
| `data/fetch` | Downloads the OurAirports CSV over HTTPS. |

The default configurations use the fixed seed. Neither exposes a CSV import
endpoint. In [monolith mode](config/tarmac-monolith.json), one Tarmac process
runs init, seed and lookup. In split mode, [data-manager](config/tarmac-data-manager.json)
runs init and seed while [lookup](config/tarmac-lookup.json) serves requests
against the same database.

## Build and verify

Use Go 1.25 or newer, Docker with Linux containers, Python 3.9 or newer,
curl and OpenSSL with `-addext`. Docker and Go must use the same CPU
architecture. On Linux, the race detector in `make tests` requires cgo
(`CGO_ENABLED=1`) and a C compiler such as GCC or Clang on your `PATH`.
Run these commands from the root of the repository.

```sh
set -e
make tests
make lint  # requires golangci-lint
make build
tmp=$(mktemp -d)
curl -fLsS https://raw.githubusercontent.com/davidmegginson/ourairports-data/94e1aa5ecf4c882269de48952bcabd4f00deee78/airports.csv -o "$tmp/airports.csv"
git clone https://github.com/tarmac-project/tarmac.git "$tmp/runtime"
for rev in b3dba280bb471e8d802265c07c736f1cb584d8f0 76b1f6599b0d5244c4063932d9a2924956557b62
do
  git -C "$tmp/runtime" checkout --detach "$rev"
  (cd "$tmp/runtime" && CGO_ENABLED=0 GOOS=linux go build -o "$tmp/tarmac" ./cmd/tarmac)
  python3 tests/sdk_smoke.py "$tmp/tarmac" "$tmp/airports.csv"
done
```

The same TinyGo 0.38.0 guests run on [Tarmac v0.10.0](https://github.com/tarmac-project/tarmac/releases/tag/v0.10.0)
and [upstream revision 76b1f65](https://github.com/tarmac-project/tarmac/commit/76b1f6599b0d5244c4063932d9a2924956557b62).
The release only registers `sql.query`. Writers switch to that callback
when the host explicitly reports a missing `sql.exec`. Fetch ignores the
incompatible HTTP header map on both hosts and verifies the body by SHA-256.

Each run starts fresh MySQL and Redis containers on private networks without
publishing ports. The test pauses each dependency separately in split mode
and checks recovery without restarting Tarmac. A third configuration adds
a temporary load route, disables periodic seeding and serves the downloaded
snapshot over HTTPS at its original hostname inside Docker. The test removes
its containers and networks on exit.

### Importing the snapshot

The fetch guest requires HTTP 200 and the exact bytes of the pinned
[OurAirports snapshot](https://github.com/davidmegginson/ourairports-data/tree/94e1aa5ecf4c882269de48952bcabd4f00deee78).
Set `APP_HTTP_CLIENT_MAX_RESPONSE_BODY_SIZE=16777216` on the importing
runtime. The 10 MiB default cuts off the 12,791,881-byte file. A digest
mismatch stops the import before any writes. To update the snapshot, change
the revision and digest in fetch and the smoke test, then check the new
column layout and expected counts.

Of 86,592 rows, 50,379 have no local code. The other 36,213 upserts produce
34,717 distinct keys. Local codes can repeat across countries. The last row
wins, so a code such as LAX can identify a different airport after import.
The test compares every stored column with an independent CSV parse.

Run imports without concurrent lookups or seed jobs, with a dedicated Redis
cache shared by the importer and lookup service. Each upsert invalidates the
matching cached record. Imports are not atomic. If a write or invalidation
fails, restore the dependency and rerun the same snapshot before serving
traffic. After import, serve traffic with the lookup-only configuration.
Keep the data manager stopped. Even with periodic seeding disabled, running
init again overwrites imported rows with seed data. If init runs, replay the
import offline before resuming traffic.

## Running the service

For an interactive split deployment, run the following command. The Compose files use the moving `unstable` runtime image and fixed container names and ports, including port 80 for lookup.

```console
$ make run
```

This project leverages Docker Compose to run the services and their dependencies. Once the lookup service starts and data is loaded, you can access the API by calling <http://localhost/>.

```console
$ curl -X POST http://localhost/ -d '{"local_code": "PHX"}'
{"ok":true,"source":"sql","airport":{"local_code":"PHX","name":"Phoenix Sky Harbor International Airport","country":"US","emoji":"🇺🇸","type":"large_airport","type_emoji":"🛫","status":"open"}}
```

Repeat the request to see `"source":"cache"`. Check `ok` even on HTTP 200. An unknown code returns `ok: false` with stage `sql_query` and error `airport not found`.

### Non-Functionals

One of the best things about Tarmac is its out-of-the-box, non-functional capabilities. With Tarmac, you can think less about making systems reliable and more about your application logic.

The below section provides a high-level overview of the non-functionals implemented within this service.

#### Health and Readiness Checks

This service offers out-of-the-box health and readiness checks accessible via the following end-points.

##### `/health`

The health end-point reflects the liveness of this service. The logic behind this end-point is to return a 200 OK once the HTTP server runs.

##### `/ready`

The pinned runtime checks maintenance mode and the configured key-value store. Verify MySQL separately with an uncached lookup.

#### Observability

This service leverages metrics and logging for observability.

##### Logging

Users can enable Debug and Trace logging via the environment variable configuration.

##### Metrics

Application metrics are exposed via the `/metrics` end-point. A dashboard is available at <http://localhost:3000> (username: admin, password: example).

#### Caching

This service leverages caching. Tarmac supports multiple caching backends via its Key:Value store interface. The default deployment uses Redis, with an in-memory cache used for the load-testing deployment.

## Project Structure

There are three critical directories within this repository: config, functions, & pkg.

### Config

The configuration directory holds both the Tarmac configuration and any ancillary configuration files.

### Functions

The functions directory is home to the source code for the various serverless functions that comprise this application. 

### Pkg

The pkg directory is a traditional Go packages directory with packages used and imported throughout this application.

## Contributions

Contributions to this project are welcome! If you have a simple suggestion, please open a pull request. You are encouraged to open an issue for more complex suggestions.
