package aws

import (
	"strings"
	"testing"

	"github.com/unicrons/tagctl/internal/types"
)

func TestCheckTarget(t *testing.T) {
	p := &Provider{accountID: "111111111111", partition: "aws"}
	for _, ok := range []types.Resource{
		{Type: "aws_instance", ID: "i-1", ARN: "arn:aws:ec2:eu-west-1:111111111111:instance/i-1"},
		{Type: "aws_s3_bucket", ID: "logs", ARN: "arn:aws:s3:::logs"},
		{Type: "aws_ami", ID: "ami-1", ARN: "arn:aws:ec2:eu-west-1::image/ami-1"},
		{Type: "aws_instance", ID: "i-1"},
	} {
		if err := p.checkTarget(ok); err != nil {
			t.Errorf("checkTarget(%s) = %v", ok.ARN, err)
		}
	}
	for _, tc := range []struct {
		r    types.Resource
		want string
	}{
		{types.Resource{Type: "aws_sqs_queue", ARN: "arn:aws:sqs:eu-west-1:222222222222:q"}, "not in account 111111111111"},
		{types.Resource{Type: "aws_sqs_queue", ARN: "arn:aws-cn:sqs:cn-north-1:111111111111:q"}, "not in partition aws"},
		{types.Resource{Type: "aws_instance", ID: "i-aaa", ARN: "arn:aws:ec2:eu-west-1:111111111111:instance/i-bbb"}, "different resources"},
		{types.Resource{Type: "aws_sqs_queue", ARN: "not-an-arn"}, "invalid ARN"},
	} {
		if err := p.checkTarget(tc.r); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("checkTarget(%+v) = %v, want %q", tc.r, err, tc.want)
		}
	}
}
