# S3 sources

An S3 source makes Markdown prompts in an AWS S3-compatible bucket available to NightAgent. A waiting object is a library item until it is scheduled through the queue. Set `schedule_by_name: true` only when every runnable object in the source should be considered at each start.

NightAgent uses its own small SigV4 client and the Go standard library. It does not read ambient `AWS_*` credentials, follow redirects, use an HTTP proxy, query instance metadata, or upload multipart objects.

## Configuration

```yaml
sources:
  - id: lab-minio
    kind: s3
    name: Lab MinIO
    endpoint: https://minio.example.com
    region: us-east-1
    bucket: nightagent
    addressing: auto
    prefix: team-a/
    inbox: inbox/
    outputs: outputs/
    access_key_id: nightagent
    secret_access_key: ''
    ca_file: /etc/nightagent/minio-ca.pem
    refresh_interval: 1m
    schedule_by_name: true
    snapshot: move
    timeout: 30s
```

Set the secret outside YAML when possible:

```sh
NIGHTAGENT_SOURCE_LAB_MINIO_SECRET_ACCESS_KEY='replace-me'
```

| Field               | Default                     | Meaning                                                                                      |
| ------------------- | --------------------------- | -------------------------------------------------------------------------------------------- |
| `endpoint`          | AWS for the selected region | `http` or `https` origin, with no path, query, user information or fragment.                 |
| `region`            | `us-east-1`                 | SigV4 region. Use `auto` where the provider requires it, including R2.                       |
| `bucket`            | required                    | DNS-style S3 bucket name.                                                                    |
| `addressing`        | `auto`                      | `path`, `virtual`, or `auto`. Auto uses virtual-host style for AWS and path style elsewhere. |
| `prefix`            | empty                       | Root for this source. Relative, with no `..`; normalized to end in `/`.                      |
| `inbox`             | `inbox/`                    | Prompt-object prefix below `prefix`.                                                         |
| `outputs`           | `outputs/`                  | Published-copy prefix below `prefix`; empty disables copies. It cannot overlap `inbox`.      |
| `access_key_id`     | empty                       | Access key. An empty key and secret are allowed only for a read-only source.                 |
| `secret_access_key` | empty                       | Secret value; masked and scrubbed.                                                           |
| `session_token`     | empty                       | Optional temporary-credential token; also treated as a secret.                               |
| `ca_file`           | empty                       | PEM certificate authorities added to the system roots.                                       |
| `refresh_interval`  | `1m`                        | Waiting-list cache duration, from 10 seconds to 1 hour.                                      |

For AWS, leave `endpoint` empty. For MinIO, normally set an explicit endpoint and `addressing: path`. An R2 endpoint looks like `https://ACCOUNT_ID.r2.cloudflarestorage.com` and uses `region: auto` with path addressing.

Plain HTTP is intended only for a loopback development server. Connection testing warns when a remote endpoint uses it, because credentials and prompt contents would travel without encryption. A custom CA file is read when the source opens; an unreadable or invalid file prevents the source from opening.

## Object layout

With the example above, NightAgent uses these keys:

```text
team-a/inbox/1-plan.md
team-a/inbox/1-plan.files/context.txt
team-a/.nightagent/claims/1-plan.md@ETAG
team-a/.nightagent/probe/...
team-a/outputs/results/RUN/STEP.md
team-a/outputs/results/RUN/STEP.diff
team-a/outputs/results/RUN/STEP/...
team-a/outputs/responses/RUN/STEP.html
```

Prompt objects are at most 8 MiB. Keys ending in `/`, nested keys, and names that are not safe prompt file names are not prompts. A prompt's supporting files live below `<stem>.files/`; their names and totals obey the global `files.max_count` and `files.max_mb` limits. The source writes supporting files before making a put-back prompt visible.

NightAgent always keeps the original results locally. The `outputs` tree is a published copy. Regular files are hashed and streamed with one PUT each; files larger than 5 GiB require multipart upload and are refused. NightAgent never removes a published run. Apply bucket lifecycle rules for remote retention.

## Claims and permissions

Only sources with `schedule_by_name` use claims. Each claim is created with `If-None-Match: *`. A committed run removes its prompt with `If-Match`, then removes the claim. An interrupted start releases its claims; a later start sweeps claims left by this NightAgent when their token has no run. Claims from another instance remain held and have no clock-based expiry.

Connection testing writes a dot-named probe twice. If the second conditional PUT succeeds, the store ignored `If-None-Match`; NightAgent reports `conditional writes are not supported: one NightAgent only`. It continues by design, but two NightAgent instances can then take the same prompt.

Grant the configured identity only the selected bucket and prefixes. It needs list, get, head, put and delete access for the inbox, `.nightagent`, and outputs. A read-only source needs only list and get access. Deny redirects at the network boundary as well as in NightAgent.

Anyone who can write a source's inbox can supply prompt front matter such as `workdir`, `model`, and `extra_args`. Those values reach the unattended harness command. Treat inbox write access like access to the NightAgent service account.

## Troubleshooting

- `set region: ...` means the server returned a bucket-region hint. Change `region` to that value.
- `SignatureDoesNotMatch` usually means the region, credentials, endpoint host, or an intermediary rewriting the path is wrong.
- TLS errors after setting `ca_file` mean the file did not contain the issuing CA chain or the endpoint name does not match its certificate.
- `PreconditionFailed` during a normal claim means another instance won it. During connection testing it is the expected proof that conditional writes work.
- A source can list but not publish when its identity lacks PUT or DELETE on `outputs`.
- NightAgent retries list, get, head and delete requests up to three times for connection errors, throttling, and server errors. The source timeout still bounds the whole operation.

Use the optional **S3 live** workflow or run `sh testdata/s3/e2e.sh` to verify the contract against MinIO. The harness builds the last community release source commit because its official Quay image is no longer publicly pullable, binds only to `127.0.0.1:18201`, and removes its container and volume on exit.
