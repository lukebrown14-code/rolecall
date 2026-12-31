# Security policy

## Reporting a vulnerability

Report vulnerabilities privately: open the repository's Security tab and choose Report a
vulnerability. This creates a private advisory only maintainers can see. Do not use a public
issue. If private reporting is unavailable, contact the maintainers privately through GitHub.

## Known residual risk: `fetch_ad`

`fetch_ad` sends an address the client's model wrote to a host it chose. A model misled by
a hostile job ad can still put short strings from the Owner's data in that address, within
its limits (2,000 characters, 1,024 in the query string). Rolecall refuses local and
private hosts but cannot tell a job ad's address from any other. Set the MCP client to ask
before each `fetch_ad` call and check the host. Each call is recorded, by host, in the
Workspace's `.rolecall-activity.log` (docs/reference/mcp.md), so the Owner can review which hosts were
contacted.

`capture_lead` makes no web request. It saves an ad from the copy `fetch_ad` kept, by its
`ad_ref`, so allowing `capture_lead` without a prompt opens no way to send data out.
