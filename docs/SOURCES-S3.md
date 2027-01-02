# S3 sources

An S3 source makes Markdown prompts in an AWS S3-compatible bucket available to NightAgent. A waiting object is a library item until it is added to the chain. Set `schedule_by_name: true` only when every runnable object in the source should be considered at each start.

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

Set the secret outside YAML when possible, in `nightagent.env` or the container's environment:

```sh
NIGHTAGENT_SOURCE_LAB_MINIO_SECRET_ACCESS_KEY=replace-me
```

The source itself, with its `region` and `bucket`, must be in the YAML file. A variable cannot add one.

| Field               | Default                     | Meaning                                                                                      |
| ------------------- | --------------------------- | -------------------------------------------------------------------------------------------- |
| `endpoint`          | AWS for the selected region | `http` or `https` origin, with no path, query, user information or fragment.                 |
| `region`            | required                    | SigV4 region. Use `auto` where the provider requires it, including R2.                       |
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
team-a/.nightagent/claims/1-plan.md@ETAG@UNIXTIME
team-a/.nightagent/probe/...
team-a/outputs/results/RUN/STEP.md
team-a/outputs/results/RUN/STEP.diff
team-a/outputs/results/RUN/STEP/...
team-a/outputs/responses/RUN/STEP.html
```

Prompt objects are at most 8 MiB. Keys ending in `/`, nested keys, and names that are not safe prompt file names are not prompts. A prompt's supporting files live below `<stem>.files/`; their names and totals obey the global `files.max_count` and `files.max_mb` limits. The source writes supporting files before making a put-back prompt visible.

NightAgent always keeps the original results locally. The `outputs` tree is a published copy. Regular files are hashed and streamed with one PUT each; files larger than 5 GiB require multipart upload and are refused. NightAgent never removes a published run. Apply bucket lifecycle rules for remote retention.

## Claims

Claims keep two NightAgents from running the same prompt. Only sources with `schedule_by_name: true` and `snapshot: move` that are not read-only make them. Each claim is created with `If-None-Match: *` and names one exact object, by its ETag and time of change. A claim counts only when the second in which the prompt was written is over, so a start can wait up to one second for a prompt that has just arrived. The claim also lists the prompt's files as the run took them, and records the digest of the prompt's text, read together with its ETag. A committed run removes its prompt and those files with `If-Match`, then removes the claim. If the prompt or its files changed before that, all of it stays and runs next time. A prompt is also removed only when its text is one that the run recorded (`source_digest` of the step): when the run has another text of that name, such as an older one from the chain, the claim is deleted and the prompt stays and runs later. The start decides from the digest in the claim and reads nothing from the bucket for it. A run or a claim from an older release has no digest, and the ETag of the claim decides as before. The delete carries the ETag and nothing else, so the same bytes put again in between are not told apart from the ones that ran. An interrupted start releases its claims; a later start sweeps claims left by this NightAgent when their token has no run.

A claim of another NightAgent holds a prompt only while the prompt and its files are the ones it took. If you replace either, the new version can run.

Renaming a prompt claims it first. If NightAgent stops in the middle, its next start finishes or undoes the rename. If it cannot tell whether the new name already ran, the prompt stays held and `held_by` names the claim. Delete that claim to free the prompt.

Claims from another NightAgent remain held and never expire, because a clock cannot tell a slow night from a lost machine. If that NightAgent is gone for good, delete its objects below `<prefix>.nightagent/claims/` by hand. Check first that it does not run any more: a prompt whose claim is deleted can run again.

New prompts and their files are created with `If-None-Match: *` too, and carry the metadata `nightagent-put`, so two NightAgents that add the same name do not touch each other's files.

S3 deletes by content, not by version. A prompt that is replaced with the very same bytes in the moment between the last look and the removal is removed without another run.

Some storage ignores `If-None-Match`. The connection test finds out by writing its test file twice, and warns: "This storage has no conditional writes, so use it with one NightAgent only." You can still save and use such a source.

## Test the connection

A new or changed connection must pass the test before it can be saved, see [Add, test and order sources](SOURCES.md#add-test-and-order-sources).

1. One listing of the inbox answers `reach`, `sign_in` and `list`. If the inbox holds an object, its metadata is read too, so a key that may list but not read is found.
2. `write` puts a file with a random name below `<prefix>.nightagent/probe/`, tries to write it again, and deletes it.
3. `outputs` does the same once below `<prefix>outputs/`.

Nothing is written for a read-only source. If it has an outputs location, the test warns that copying answers was not tested. The test does not write to the inbox, so it cannot show that taken prompts may be deleted there.

## Permissions

Give NightAgent a key of its own that can reach only this bucket and prefix. This is the smallest AWS policy for the example above. Replace `nightagent` with your bucket and `team-a/` with your prefix, or leave the prefix out if you have none:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "List",
      "Effect": "Allow",
      "Action": "s3:ListBucket",
      "Resource": "arn:aws:s3:::nightagent",
      "Condition": {
        "StringLike": {
          "s3:prefix": ["team-a/inbox/*", "team-a/.nightagent/*", "team-a/outputs/*"]
        }
      }
    },
    {
      "Sid": "ReadWriteDelete",
      "Effect": "Allow",
      "Action": ["s3:GetObject", "s3:PutObject", "s3:DeleteObject"],
      "Resource": [
        "arn:aws:s3:::nightagent/team-a/inbox/*",
        "arn:aws:s3:::nightagent/team-a/.nightagent/*",
        "arn:aws:s3:::nightagent/team-a/outputs/*"
      ]
    }
  ]
}
```

| Permission        | Used for                                                                                                               |
| ----------------- | ---------------------------------------------------------------------------------------------------------------------- |
| `s3:ListBucket`   | Listing prompts, prompt files, claims and published files. NightAgent asks with `ListObjectsV2`, always with a prefix. |
| `s3:GetObject`    | Reading prompts, prompt files and claims, and `HEAD` requests. AWS also needs it to delete with `If-Match`.            |
| `s3:PutObject`    | Claims, answers, the connection test, and prompts saved or put back from the app.                                      |
| `s3:DeleteObject` | Removing taken prompts, claims, test files, and files that a step no longer has.                                       |

- `HEAD` needs `s3:GetObject`; there is no permission of that name. For a missing object, AWS answers 404 only to a key that may list the bucket, and 403 otherwise. If a request for a missing object is refused with the `s3:prefix` condition above, remove the condition and keep the `Resource` lines.
- **Read-only source:** `s3:GetObject` on the inbox, and `s3:ListBucket` with the prefix `team-a/inbox/*`. With `schedule_by_name: true` add the prefix `team-a/.nightagent/claims/*` and `s3:GetObject` there, because a start looks for the claims of others. If it has outputs, add the outputs lines as well, or set `outputs: ''`.
- A bucket encrypted with your own KMS key also needs `kms:Decrypt` and `kms:GenerateDataKey` on that key.
- MinIO takes the same document, and other storage with AWS-style policies usually does. R2 API tokens are limited to buckets, not prefixes, so give NightAgent a bucket of its own there.

Do not make the bucket public. Anyone who can write a source's inbox can supply prompt front matter such as `workdir`, `model`, and `extra_args`. Those values reach the unattended harness command. Treat inbox write access like access to the NightAgent service account.

## Lifecycle rules

NightAgent never removes a published run, so let the bucket do it. Limit every rule to a prefix:

| Prefix                        | Advice                                                                                                  |
| ----------------------------- | ------------------------------------------------------------------------------------------------------- |
| `<prefix>outputs/`            | Expire after as many days as you want to keep the copies. The originals stay on the NightAgent machine. |
| `<prefix>inbox/`              | Never expire. Prompts would disappear before they run.                                                  |
| `<prefix>.nightagent/claims/` | Never expire. A prompt that ran but could not be removed would run again.                               |
| `<prefix>.nightagent/probe/`  | One day is safe. Test files are normally deleted at once.                                               |

In a bucket with versioning, a delete only hides the object. Add a rule that expires noncurrent versions, or removed prompts and old answers stay and cost money. NightAgent makes no multipart uploads, so it leaves none unfinished. Do not use a rule that moves the inbox or claims to an archive storage class, because they could not be read at a start.

## Troubleshooting

- **`reach` fails:** the endpoint is wrong, the storage does not answer, or its certificate is not trusted. For a CA of your own, set `ca_file` to a file with the issuing chain. Check whether the endpoint begins with `http` or `https`.
- **`sign_in` fails:** the key or the region is wrong. If the message names a region, change `region` to it. A clock that is minutes off also makes the storage refuse the key.
- **`list` fails:** the key is right, but the bucket does not exist, is in another region, or the key may not list or read the inbox.
- **`write` or `outputs` fails:** the key lacks `s3:PutObject` or `s3:DeleteObject` below that prefix. If the message says that a test file is still there, delete it yourself.
- **"Enter the credentials again":** you changed the endpoint or the CA file. A stored key is not sent to a new address.
- **A prompt stays held:** another NightAgent holds its claim, see [Claims](#claims).
- **A copy waits:** see the error on the step or in `source.publish_failed`. After the cause is gone, **Copy now** sends it at once.
- NightAgent retries list, get, head and delete requests up to three times for connection errors, throttling, and server errors. The source timeout still bounds the whole operation.

Use the optional **S3 live** workflow or run `sh testdata/s3/e2e.sh` to verify the contract against MinIO. The harness builds the last community release source commit because its official Quay image is no longer publicly pullable, binds only to `127.0.0.1:18201`, and removes its container and volume on exit.
