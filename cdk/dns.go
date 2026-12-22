package main

import (
	"fmt"
	"strings"

	"github.com/aws/aws-cdk-go/awscdk/v2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsroute53"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsses"
	"github.com/aws/constructs-go/constructs/v10"
	"github.com/aws/jsii-runtime-go"
)

// zoneConfig is one Route 53 hosted zone and the email records it needs. Projects that
// deploy into the zone (API domains, certificate validation, ...) keep creating their own
// records; this stack owns only the zone and its email records, which several projects
// share and none of them should change.
type zoneConfig struct {
	// Domain is the zone's name, e.g. "example.com".
	Domain string
	// HostedZoneID is set for a zone that already exists, to its ID: the zone must be imported
	// (README "Importing an existing zone"), and CI refuses to deploy until it has been. Leave
	// it empty for a new domain, and the stack creates the zone.
	HostedZoneID string
	// Fastmail adds the records Fastmail needs to receive mail for the domain and its
	// subdomains, and to sign mail it sends: MX on the apex and on *.<domain>, SPF, and DKIM.
	Fastmail bool
	// SESIdentity verifies the domain in Amazon SES (in this stack's region) with Easy DKIM,
	// so any project in the account can send from an address on the domain. SES allows one
	// identity per domain in the account, so projects must not create their own.
	SESIdentity bool
}

var zones = []zoneConfig{
	{
		Domain:       "lunchbuddiesapp.com",
		HostedZoneID: "Z06652991WJMIVK3Y60MY",
		Fastmail:     true,
		SESIdentity:  true,
	},
	{
		Domain:       "quinnweber.com",
		HostedZoneID: "Z07290422T6PHN4TKVNW0",
		Fastmail:     true,
		SESIdentity:  true,
	},
	{
		Domain:       "quandafest.com",
		HostedZoneID: "Z01552493CZXXJEIIZ9CM",
		Fastmail:     true,
		SESIdentity:  true,
	},
}

// Fastmail's settings for a custom domain.
var (
	fastmailMX  = []string{"10 in1-smtp.messagingengine.com", "20 in2-smtp.messagingengine.com"}
	fastmailSPF = `"v=spf1 include:spf.messagingengine.com ?all"`
)

const emailRecordTTL = "3600"

// importedZoneMetadata marks a hosted zone resource that must be imported, not created.
const importedZoneMetadata = "ExistingHostedZoneId"

// createZone creates (or, the first time, imports) one hosted zone and its email records.
func createZone(scope constructs.Construct, z zoneConfig) {
	id := constructID(z.Domain)

	zone := awsroute53.NewCfnHostedZone(scope, jsii.String(id+"HostedZone"), &awsroute53.CfnHostedZoneProps{
		Name: jsii.String(z.Domain),
	})
	// Deleting the zone would take every project's DNS (and mail) down with it, so it stays
	// even if it's removed from this app or the stack is deleted.
	zone.ApplyRemovalPolicy(awscdk.RemovalPolicy_RETAIN, nil)
	if z.HostedZoneID != "" {
		// Read by check-zones-imported.sh: a deploy would create a second zone with the same
		// name instead of adopting this one.
		zone.AddMetadata(jsii.String(importedZoneMetadata), jsii.String(z.HostedZoneID))
	}

	// protect adds a Route 53 record protection for the record, so it can't be changed or deleted
	// from the console, the API or another project's stack. Changing a protected record here
	// takes two deploys: one to remove its protection, then one to change the record (README
	// "Changing an email record").
	protect := func(recordID string, rs awsroute53.CfnRecordSet, name, recordType *string) {
		protection := awscdk.NewCfnResource(scope, jsii.String(id+recordID+"Protection"), &awscdk.CfnResourceProps{
			Type: jsii.String("AWS::Route53::RecordSetProtection"),
			Properties: &map[string]interface{}{
				"HostedZoneId": zone.Ref(),
				"RecordName":   name,
				"RecordType":   recordType,
			},
		})
		// The record must exist before it's protected, and outlive its protection.
		protection.AddDependency(rs)
	}

	record := func(recordID string, name, recordType *string, values ...*string) {
		rs := awsroute53.NewCfnRecordSet(scope, jsii.String(id+recordID), &awsroute53.CfnRecordSetProps{
			HostedZoneId:    zone.Ref(),
			Name:            name,
			Type:            recordType,
			Ttl:             jsii.String(emailRecordTTL),
			ResourceRecords: &values,
		})
		protect(recordID, rs, name, recordType)
	}

	if z.Fastmail {
		record("FastmailMX", jsii.String(z.Domain), jsii.String("MX"), *jsii.Strings(fastmailMX...)...)
		// The wildcard covers subdomains (Fastmail subdomain addressing), but only names with
		// no records of their own or beneath them. A subdomain that's a CNAME (e.g. a website
		// on CloudFront) can't receive mail at all: a CNAME name can't have an MX record.
		record("FastmailWildcardMX", jsii.String("*."+z.Domain), jsii.String("MX"), *jsii.Strings(fastmailMX...)...)
		record("FastmailSPF", jsii.String(z.Domain), jsii.String("TXT"), jsii.String(fastmailSPF))
		for i := 1; i <= 3; i++ {
			record(fmt.Sprintf("FastmailDkim%d", i), jsii.String(fmt.Sprintf("fm%d._domainkey.%s", i, z.Domain)),
				jsii.String("CNAME"), jsii.String(fmt.Sprintf("fm%d.%s.dkim.fmhosted.com", i, z.Domain)))
		}
	}

	if z.SESIdentity {
		identity := awsses.NewCfnEmailIdentity(scope, jsii.String(id+"SesIdentity"), &awsses.CfnEmailIdentityProps{
			EmailIdentity: jsii.String(z.Domain),
		})
		dkim := [][2]*string{
			{identity.AttrDkimDnsTokenName1(), identity.AttrDkimDnsTokenValue1()},
			{identity.AttrDkimDnsTokenName2(), identity.AttrDkimDnsTokenValue2()},
			{identity.AttrDkimDnsTokenName3(), identity.AttrDkimDnsTokenValue3()},
		}
		for i, r := range dkim {
			record(fmt.Sprintf("SesDkim%d", i+1), r[0], jsii.String("CNAME"), r[1])
		}
	}

	awscdk.NewCfnOutput(scope, jsii.String(id+"HostedZoneId"), &awscdk.CfnOutputProps{
		Value: zone.Ref(),
	})
}

// constructID turns "example.com" into "ExampleCom".
func constructID(domain string) string {
	var b strings.Builder
	for _, part := range strings.FieldsFunc(domain, func(r rune) bool { return r == '.' || r == '-' }) {
		b.WriteString(strings.ToUpper(part[:1]) + part[1:])
	}
	return b.String()
}

// NewDNSStack holds the hosted zones and the email records several projects share.
func NewDNSStack(scope constructs.Construct, id string, props *awscdk.StackProps) awscdk.Stack {
	stack := awscdk.NewStack(scope, jsii.String(id), props)
	for _, z := range zones {
		createZone(stack, z)
	}
	return stack
}
