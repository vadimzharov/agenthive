# Administration API

This guide explains the purpose and scope of fleet administration settings. The
[API reference](../api/index.md) remains authoritative for exact fields,
request bodies, response schemas, status codes, and access requirements.

## Instance defaults

Agent defaults seed new instances. Updating them does not rewrite existing
instance specifications. Runtime classes describe available cluster execution
environments; the user field gating settings control which optional instance
fields non-admin callers may set.

## Exposure and storage

The domain setting supplies defaults for generated hostnames. Routing settings
select Ingress or Gateway API exposure and shared route metadata. These values
affect newly rendered resources when an instance is created or updated. The
storage class setting selects the default class for new claims; existing volume
claims retain their class.

`GET /api/storage-defaults` returns the effective config, data, and workspace
PVC sizes and is readable by users. Administrators update the values with
`PUT /api/storage-defaults`; each field must be a positive Kubernetes quantity.
The defaults for new instances are 10Gi, 40Gi, and 40Gi respectively unless
overridden. Explicit sizes on create take precedence. Instance sizes cannot be
changed through `PUT /api/instances/{id}`; a changed value returns HTTP 400
until safe volume expansion is supported.

## Capabilities and harness

The capability catalog describes available extensions and their configurable
fields. Capability fleet settings provide shared values consumed by capability
definitions. Buildkit isolation is separately exposed as a user-readable
projection for the create and edit flow; the full fleet settings remain
administrative.

Harness settings control the default tool images, runtime image, capability
images, resource defaults, labels, and built-in skills used while rendering
instance workloads. Changes that affect an already-created instance are
reported as update availability and take effect when that instance is updated.

## Credentials and ownership

Credential values are write-only. The API returns credential metadata, never
stored secret values. Owner administration and rekeying are sensitive actions;
use the operation-specific authorization requirements in the reference and
start owner rekeying with its dry-run mode.
