# portmonitor

`portmonitor` watches TCP and UDP ports on one or many hosts. Every few seconds it checks each port on both protocols and prints one colored line per port, marking any state that changed since the previous round.

It uses only the Go standard library, so the same source builds on Linux and macOS, on amd64 and arm64.

## Build

Build it on the machine where it will run:

```sh
cd portmonitor
go build -o portmonitor .
```

It needs Go 1.21 or newer. No root is required to run it.

## Usage

```sh
./portmonitor 10.0.0.5 22 80 443
./portmonitor ips.txt 22 80              # hosts from a file
./portmonitor example.com 53,123 8000-8010
./portmonitor -once -tcp 10.0.0.5 22     # one round, TCP only
```

The first argument is a host (IP or name) or a file. A file holds any number of hosts per line; `#` starts a comment. Ports can be single numbers, comma lists or ranges.

| Option | Meaning |
|---|---|
| `-i <sec>` | Seconds between rounds. Default 5. |
| `-t <sec>` | Timeout per check. Default 2. |
| `-once`, `-1` | Run one round and exit. |
| `-tcp` | Check TCP only. |
| `-udp` | Check UDP only. |
| `-no-color` | Plain output. Color is also off with `NO_COLOR=1` or when the output is not a terminal. |

Options can go anywhere on the command line.

## Output

```text
  [22:25:41] TCP OPEN      UDP CLOSED         10.0.0.5:22  [ssh]
  [22:25:42] TCP FILTERED  UDP OPEN|FILTERED  10.0.0.5:443 [https]
  [22:25:45] TCP CLOSED    UDP CLOSED         10.0.0.5:22  [ssh] << TCP was OPEN
```

| State | Protocol | Meaning |
|---|---|---|
| `OPEN` | TCP | The connection was accepted. |
| `OPEN` | UDP | Something answered the probe. |
| `CLOSED` | TCP | The host refused the connection. |
| `CLOSED` | UDP | The host rejected the packet (ICMP port unreachable). |
| `FILTERED` | TCP | No answer before the timeout: a firewall drops it, or the host is down. |
| `OPEN\|FILTERED` | UDP | No answer. The port is open but quiet, or the packet was dropped. UDP can't tell these apart. |
| `UNREACH` | both | No route to the host or network. |
| `UNRESOLVED` | host | The name did not resolve. Shown once per host. |
| `ERROR` | both | A local problem; the line says which. |

The `[service]` is the usual name for that port from `/etc/services`, not what really runs there. A name is resolved again on every round and its address is shown in parentheses.

## How UDP is checked

An open UDP port only shows as `OPEN` if the service answers, and most services ignore junk. These ports get a valid request for their protocol; every other port gets a single byte:

| Port | Probe |
|---|---|
| 53 | DNS query |
| 111 | rpcbind NULL call |
| 123 | NTP client request |
| 137 | NetBIOS node status |
| 161 | SNMPv3 discovery, then SNMPv1 `public` |
| 443, 8443 | QUIC version negotiation (HTTP/3) |
| 1194 | OpenVPN client reset (no answer when the server uses `tls-auth` or `tls-crypt`) |
| 1900 | SSDP search |
| 3478, 19302 | STUN binding request |
| 5353 | mDNS service list |

Each probe is sent twice, so one lost packet does not look like a state change.

Linux hosts answer closed UDP ports with about one ICMP error per second after a short burst. Past that they stay silent and a closed port looks `OPEN|FILTERED`. To avoid this, the first 5 UDP probes to a host go out at once and the rest go about one per second. A round with many UDP ports on one host is slower for that reason; use `-tcp` if you only need TCP.
