# infrastructure

![CI](https://github.com/qsweber/infrastructure/actions/workflows/production.yml/badge.svg)

An AWS CDK (Go) app in `cdk/` (account `120356305272`, `us-west-2`) for infrastructure that other
repos depend on but shouldn't change. It has two stacks:

- `github-actions-deploy`, described below
- `dns`, the hosted zones and the email records that projects share (see [DNS and email](#dns-and-email))

The `github-actions-deploy` stack lets GitHub Actions deploy to AWS without storing AWS keys as secrets:

- an IAM OIDC provider for `token.actions.githubusercontent.com`
- the `github-actions-deploy` IAM role, which workflows in the repos listed in
  `githubDeployRepos` (`cdk/github_oidc.go`) can assume

Pull requests run `gofmt`, `go vet`, `cdk synth`, and `cdk diff` for both stacks; merges to `main`
deploy both. Both also run `cdk/check-zones-imported.sh` (see [DNS and email](#dns-and-email)). Both assume the role themselves, so this repo needs no AWS secrets either.

## Using the role from a workflow

```yaml
permissions:
  id-token: write
  contents: read

steps:
  - uses: aws-actions/configure-aws-credentials@v4
    with:
      role-to-assume: arn:aws:iam::120356305272:role/github-actions-deploy
      aws-region: us-west-2
```

To allow a new repo, add it to `githubDeployRepos` and merge to `main`.

## Local usage

Prerequisites: Go 1.25.8+, Node.js 22+, AWS credentials.

```bash
cd cdk
npm install
npx cdk diff github-actions-deploy
npx cdk deploy github-actions-deploy
```

The very first deploy has to be run this way, with admin credentials, because CI uses the role
that this stack creates.

## DNS and email

The `dns` stack (`cdk/dns.go`) owns each hosted zone in `zones` and the records email depends on:

- **Fastmail** (`Fastmail: true`): MX records on the apex and on `*.<domain>`, so addresses on the
  domain and its subdomains reach Fastmail; the SPF record; and Fastmail's DKIM records
  `fm1`–`fm3._domainkey`.
- **Amazon SES** (`SESIdentity: true`): the domain's SES identity in `us-west-2` with Easy DKIM, and
  its three DKIM records. Any project in the account can send from an address on the domain by
  allowing `ses:SendEmail` on `arn:aws:ses:us-west-2:120356305272:identity/<domain>`. SES allows
  one identity per domain in the account, so projects must not create their own.

Projects keep creating their own records in these zones (API domains, certificate validation),
referencing the zone by ID. Two rules keep mail working:

- Only send from addresses on the domain itself, not a subdomain. The wildcard MX only covers names
  with no records of their own or beneath them, so a subdomain with an SES identity (DKIM records
  under it), a website or any other record doesn't receive mail. One that's a CNAME, like
  `dev.lunchbuddiesapp.com` (CloudFront), can't: a CNAME name can't have an MX record.
- Don't change these records from a project or the Route 53 console; change them here.

Each email record has a Route 53 record protection (`AWS::Route53::RecordSetProtection`), so
Route 53 refuses to change or delete it from the console, the API or another stack. A protection
covers every record with its name and type, so a project can't create its own record with that
name and type either.

Hosted zones are retained if they're removed from `zones` or the stack is deleted, and the stack
has termination protection.

### Deploying

Merges to `main` deploy the stack, like `github-actions-deploy`. To add a domain:

- **A new domain** with no hosted zone yet: add it to `zones` without a `HostedZoneID`, and merge.
  The stack creates the zone; point the domain's registrar at its name servers.
- **A domain whose zone already exists**: add it with its `HostedZoneID`, import it (below), then
  merge. The ID marks the zone as existing, and `check-zones-imported.sh` fails the pull request
  and the deploy until it's in the stack, because a deploy would create a second, empty zone with
  the same name instead of adopting it.

### Changing an email record

A protected record can't be changed in the same deploy as its protection, so it takes two pull
requests:

1. Remove the record's protection (e.g. skip its `protect` call in `cdk/dns.go`), and merge.
2. Change the record and put the protection back, and merge.

Changing both in one deploy fails, and its rollback can leave the stack in `UPDATE_ROLLBACK_FAILED`.
To recover, delete the protection (`aws route53 delete-resource-record-set-protections`), then
`aws cloudformation continue-update-rollback --stack-name dns`.

A hosted zone with protections can't be deleted, which suits zones this stack retains anyway.

### Importing an existing zone

Run these from the pull request's branch, locally, with admin credentials (`cd cdk`), before
merging it.

1. **Check the records match.** List the zone's email records and compare them to
   `npx cdk synth dns`:

   ```bash
   aws route53 list-resource-record-sets --hosted-zone-id <zone id> \
     --query "ResourceRecordSets[?Type=='MX' || Type=='TXT' || contains(Name, '_domainkey')]"
   ```

   The values in `cdk/dns.go` must match, since the deploy recreates the records from them. In
   particular, a TXT record set holds every TXT value at its name: if the apex has more than the
   SPF value, add them to `cdk/dns.go` first. Records for SES's DKIM tokens don't need to match:
   see step 2.
2. **Remove any SES identity a project created for the domain**, by deploying that project without
   it. SES identities can't be imported here while another stack owns them, and this stack
   creates a new one with new DKIM records. Sending from the domain fails until step 5.
3. **Import the zone.** CDK prompts for each resource's identifier. Enter the zone's ID for the
   hosted zone, answer `n` or leave the first field empty for everything else:

   ```bash
   npx cdk import dns
   ```

   An import can only add resources, so keep the pull request to adding the zone: other changes to
   the stack block it.

   Records can't be imported: CloudFormation identifies one by Name, HostedZoneId, Type and
   SetIdentifier, and records with simple routing have no SetIdentifier. So the existing email
   records are deleted and the deploy recreates them (step 5).
4. **Check the diff**: `npx cdk diff dns` should add the email records, the SES identity and its
   DKIM records, and change nothing else. If it fails with "already exists" for the SES identity,
   step 2 isn't deployed yet.
5. **Replace the records and deploy.** Write the existing email records, exactly as listed in step 1,
   to a Route 53 change batch with `"Action": "DELETE"` (`delete.json`), and the same with
   `"Action": "CREATE"` (`restore.json`), to put them back if something goes wrong. Then:

   ```bash
   aws route53 change-resource-record-sets --hosted-zone-id <zone id> --change-batch file://delete.json
   npx cdk deploy dns --no-rollback
   ```

   Mail to the domain is deferred, not lost, while the records are missing: about a minute, though
   a resolver that looks up the MX record meanwhile caches its absence for the SOA's negative TTL
   (15 minutes for `lunchbuddiesapp.com`). `--no-rollback` keeps the records the deploy created if
   another resource fails; if the deploy fails before creating them, apply `restore.json`. SES
   verifies the domain once its DKIM records resolve, usually within minutes.
6. **Merge** the pull request. Re-run its checks first: the import check should pass and
   `cdk diff dns` should show no changes.
