#!/usr/bin/env bash
# ONE-TIME setup (not yet run): lets GitHub Actions deploy without stored AWS keys.
# Creates the GitHub OIDC identity provider (if missing) and role tevvit-github-deploy, which only
# the "production" environment of nadeerep07/tevvit-backend can assume. Free of charge.
#
# What the role can do, and nothing else:
#   - read/write s3://tevvit-prod-backups-548545900127-aps1/releases/*   (release artifacts)
#   - run AWS-RunShellScript on the tevvit-prod server via Systems Manager and read the result
# Running a shell script on the server is root access, so protect the environment with a
# required reviewer (GitHub > Settings > Environments > production).
#
# Usage, after `aws login`: infrastructure/aws/setup-github-deploy-role.sh
set -euo pipefail
ACCOUNT=548545900127
REGION=ap-south-1
INSTANCE=i-0cdf310505801752e
REPO=nadeerep07/tevvit-backend
ROLE=tevvit-github-deploy
PROVIDER=arn:aws:iam::$ACCOUNT:oidc-provider/token.actions.githubusercontent.com

if ! aws iam get-open-id-connect-provider --open-id-connect-provider-arn "$PROVIDER" >/dev/null 2>&1; then
  aws iam create-open-id-connect-provider --url https://token.actions.githubusercontent.com \
    --client-id-list sts.amazonaws.com --tags Key=Project,Value=tevvit >/dev/null
  echo "created GitHub OIDC provider"
fi

TRUST=$(cat <<JSON
{"Version":"2012-10-17","Statement":[{"Effect":"Allow",
 "Principal":{"Federated":"$PROVIDER"},
 "Action":"sts:AssumeRoleWithWebIdentity",
 "Condition":{"StringEquals":{
   "token.actions.githubusercontent.com:aud":"sts.amazonaws.com",
   "token.actions.githubusercontent.com:sub":"repo:$REPO:environment:production"}}}]}
JSON
)
POLICY=$(cat <<JSON
{"Version":"2012-10-17","Statement":[
 {"Sid":"ReleaseArtifacts","Effect":"Allow","Action":["s3:PutObject","s3:GetObject"],
  "Resource":"arn:aws:s3:::tevvit-prod-backups-$ACCOUNT-aps1/releases/*"},
 {"Sid":"ListReleases","Effect":"Allow","Action":"s3:ListBucket",
  "Resource":"arn:aws:s3:::tevvit-prod-backups-$ACCOUNT-aps1",
  "Condition":{"StringLike":{"s3:prefix":["releases/*"]}}},
 {"Sid":"RunOnServer","Effect":"Allow","Action":"ssm:SendCommand",
  "Resource":["arn:aws:ec2:$REGION:$ACCOUNT:instance/$INSTANCE",
              "arn:aws:ssm:$REGION::document/AWS-RunShellScript"]},
 {"Sid":"ReadCommandResult","Effect":"Allow","Action":["ssm:GetCommandInvocation","ssm:ListCommandInvocations"],
  "Resource":"*"}]}
JSON
)

if aws iam get-role --role-name "$ROLE" >/dev/null 2>&1; then
  aws iam update-assume-role-policy --role-name "$ROLE" --policy-document "$TRUST"
else
  aws iam create-role --role-name "$ROLE" --assume-role-policy-document "$TRUST" \
    --max-session-duration 3600 --tags Key=Project,Value=tevvit >/dev/null
fi
aws iam put-role-policy --role-name "$ROLE" --policy-name deploy --policy-document "$POLICY"
echo "role ready: arn:aws:iam::$ACCOUNT:role/$ROLE"
