package main

import (
	"github.com/aws/aws-cdk-go/awscdk/v2"
	"github.com/aws/jsii-runtime-go"
)

const (
	account = "120356305272"
	region  = "us-west-2"
)

func main() {
	app := awscdk.NewApp(nil)

	NewGitHubActionsDeployStack(app, "github-actions-deploy", &awscdk.StackProps{
		Env: &awscdk.Environment{
			Account: jsii.String(account),
			Region:  jsii.String(region),
		},
		Description: jsii.String("GitHub Actions OIDC provider and deploy role"),
	})

	// Not deployed by CI: see README "DNS and email". Termination protection because deleting
	// it would delete every project's email records.
	NewDNSStack(app, "dns", &awscdk.StackProps{
		Env: &awscdk.Environment{
			Account: jsii.String(account),
			Region:  jsii.String(region),
		},
		Description:           jsii.String("Hosted zones and the email records projects share (Fastmail, SES)"),
		TerminationProtection: jsii.Bool(true),
		// No CDKMetadata resource: the stack is first created by `cdk import`, and an import
		// can't create resources.
		AnalyticsReporting: jsii.Bool(false),
	})

	app.Synth(nil)
}
