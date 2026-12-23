#!/bin/sh
# Runs the acceptance tests of the AWS ingestion resources (WAF, CloudFront, Supabase CDC)
# against Floci, a local AWS emulator.
# Needs Docker, the AWS CLI, Go and Terraform. No AWS account and no RawTree account.
# The delivery test puts records into a delivery stream and waits for them at test/firehose-stub.
# The end-to-end data tests are not included: they need real traffic and a real RawTree API.
set -e
# ponytail: a nightly image, because no Floci release has floci-io/floci#11792 yet. Change to a release tag when one has it.
img=${FLOCI_IMAGE:-floci/floci:nightly-12222026}
export AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test AWS_REGION=us-east-1 AWS_PAGER=
# An IP address, so that S3 requests use path-style URLs.
export AWS_ENDPOINT_URL=http://127.0.0.1:4566

cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
# Firehose delivers only to HTTPS, so the stub gets a certificate that Floci and the tests trust.
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj /CN=localhost -addext subjectAltName=DNS:localhost \
  -keyout "$tmp/key.pem" -out "$tmp/cert.pem" 2>/dev/null
go build -o "$tmp/stub" ./test/firehose-stub
"$tmp/stub" -port 9876 -tls-cert "$tmp/cert.pem" -tls-key "$tmp/key.pem" 2>"$tmp/stub.log" &
stub=$!

docker rm -f floci-acc >/dev/null 2>&1 || true
# The host network, so that Floci can deliver to the stub on localhost. One record per delivery, so the test does not wait.
docker run -d --name floci-acc --network host -v "$tmp/cert.pem:/stub-ca.pem:ro" \
  -e FLOCI_TLS_EXTRA_CA_PATH=/stub-ca.pem -e FLOCI_SERVICES_FIREHOSE_FLUSH_RECORD_COUNT=1 "$img" >/dev/null
trap 'kill $stub; docker rm -f floci-acc >/dev/null; rm -rf "$tmp"' EXIT
curl -s -o /dev/null --retry 60 --retry-delay 2 --retry-connrefused --retry-all-errors "$AWS_ENDPOINT_URL/"

web_acl() {
  aws wafv2 create-web-acl --name "$1" --scope CLOUDFRONT --default-action Allow={} \
    --visibility-config SampledRequestsEnabled=false,CloudWatchMetricsEnabled=false,MetricName="$1" \
    --query Summary.ARN --output text
}
distribution() {
  aws cloudfront create-distribution --query Distribution.Id --output text --distribution-config '{
    "CallerReference": "'"$1"'", "Comment": "'"$1"'", "Enabled": true,
    "Origins": {"Quantity": 1, "Items": [{"Id": "o", "DomainName": "example.com",
      "CustomOriginConfig": {"HTTPPort": 80, "HTTPSPort": 443, "OriginProtocolPolicy": "https-only"}}]},
    "DefaultCacheBehavior": {"TargetOriginId": "o", "ViewerProtocolPolicy": "allow-all",
      "CachePolicyId": "658327ea-f89d-4fab-a63d-7e88639e58f6"}}'
}
RAWTREE_TEST_WAF_WEB_ACL_ARN=$(web_acl acc-test-1)
RAWTREE_TEST_WAF_WEB_ACL_ARN_2=$(web_acl acc-test-2)
RAWTREE_TEST_CF_DISTRIBUTION_ID=$(distribution acc-test-1)
RAWTREE_TEST_CF_DISTRIBUTION_ID_2=$(distribution acc-test-2)
export RAWTREE_TEST_WAF_WEB_ACL_ARN RAWTREE_TEST_WAF_WEB_ACL_ARN_2 RAWTREE_TEST_CF_DISTRIBUTION_ID RAWTREE_TEST_CF_DISTRIBUTION_ID_2
vpc=$(aws ec2 create-vpc --cidr-block 10.0.0.0/16 --query Vpc.VpcId --output text)
RAWTREE_TEST_SUPABASE_SUBNETS=$(aws ec2 create-subnet --vpc-id "$vpc" --cidr-block 10.0.1.0/24 --query Subnet.SubnetId --output text)
# Not a real database: the Supabase tests check only the AWS resources of the worker.
export RAWTREE_TEST_SUPABASE_SUBNETS RAWTREE_TEST_SUPABASE_DATABASE_URL='postgres://postgres:not-a-real-password@db.invalid:5432/postgres'
export RAWTREE_ORG=floci RAWTREE_PROJECT=floci
# The stub is the RawTree API of these tests.
export RAWTREE_API_KEY=rt_floci_test RAWTREE_API_URL=https://localhost:9876

SSL_CERT_FILE="$tmp/cert.pem" TF_ACC=1 go test -timeout 30m -run 'TestAcc(Waf|Cloudfront|SupabaseCDC)Ingestion_(basic|custom|update|change|adopts|delivery)' \
  ./internal/resources/waf_ingestion/ ./internal/resources/cloudfront_ingestion/ ./internal/resources/supabase_cdc_ingestion/ "$@"
