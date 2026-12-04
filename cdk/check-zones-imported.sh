#!/usr/bin/env bash
# Fails if the synthesized dns stack has a hosted zone marked as existing (it has the
# ExistingHostedZoneId metadata) that isn't in the deployed stack yet. Deploying then would
# create a second, empty zone with the same name; import it first (README "Importing an
# existing zone"). Run from cdk/ after `cdk synth dns`.
set -euo pipefail

template=cdk.out/dns.template.json
missing=0
while IFS=$'\t' read -r logical_id zone_id; do
  [ -n "$logical_id" ] || continue
  if ! aws cloudformation describe-stack-resource --stack-name dns --logical-resource-id "$logical_id" > /dev/null 2>&1; then
    echo "::error::Hosted zone $zone_id ($logical_id) isn't in the dns stack yet. Import it before deploying: see README \"Importing an existing zone\"."
    missing=1
  fi
done < <(jq -r '.Resources | to_entries[]
  | select(.value.Type == "AWS::Route53::HostedZone" and .value.Metadata.ExistingHostedZoneId != null)
  | [.key, .value.Metadata.ExistingHostedZoneId] | @tsv' "$template")

if [ "$missing" = 0 ]; then
  echo "Every existing hosted zone is in the dns stack."
fi
exit "$missing"
