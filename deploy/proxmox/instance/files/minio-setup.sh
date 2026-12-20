#!/bin/sh
# The instance's bucket, and a MinIO user whose policy allows that bucket
# alone. Each step can run again.
set -eu
mc=$WORK/mc
export MC_CONFIG_DIR=$WORK/.mc
export MC_HOST_root="http://${MINIO_USER}:${MINIO_PASSWORD}@${MINIO_ENDPOINT#http://}"
name="openplan-$INSTANCE"

"$mc" mb --ignore-existing "root/$name"
"$mc" admin user add root "$name" "$(cat "$WORK/s3-secret-access-key")"
cat > "$WORK/policy.json" <<POLICY
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": ["s3:*"],
      "Resource": ["arn:aws:s3:::$name", "arn:aws:s3:::$name/*"]
    }
  ]
}
POLICY
"$mc" admin policy create root "$name" "$WORK/policy.json"
# Attaching a policy that's already attached fails, so check first.
if ! "$mc" admin user info root "$name" | grep -q "PolicyName: *$name\$"; then
  "$mc" admin policy attach root "$name" --user "$name"
fi
