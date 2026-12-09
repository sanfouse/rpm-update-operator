set -eu
mkdir /repo /disabled-repos
mv /etc/yum.repos.d/*.repo /disabled-repos/
cat >/etc/yum.repos.d/fixture.repo <<'EOF'
[fixture]
name=Fixture
baseurl=file:///repo
enabled=1
gpgcheck=0
EOF
for v in 1 2 3; do
  rpmbuild -bb --define "pkgver $v" /test/fixture.spec >/dev/null 2>&1
done
rpms=~/rpmbuild/RPMS/noarch
rpm -i "$rpms/operator-fixture-1-1.noarch.rpm"
publish() {
  cp "$rpms/operator-fixture-$1-1.noarch.rpm" /repo/
  createrepo_c --update /repo >/dev/null
  dnf clean metadata >/dev/null
}
check() {
  /operator worker "$1"
  cat /dev/termination-log
  echo
  python3 - "$2" "$3" <<'PY'
import json, sys
r = json.load(open('/dev/termination-log'))
assert (r['outcome'], r['exitCode']) == (sys.argv[1], int(sys.argv[2])), r
if r['outcome'] == 'Updated':
    assert r['before'] == '0:1-1.noarch' and r['after'] == '0:2-1.noarch', r
    assert 'rebootError' not in r, r
PY
}
publish 2
check '' UpdatesAvailable 100
check operator-fixture Updated 0
test "$(rpm -q --qf '%{VERSION}' operator-fixture)" = 2
check '' Current 0
check operator-fixture Current 0
check missing-operator-fixture Failed 1
publish 3
check operator-fixture Failed 1
test "$(rpm -q --qf '%{VERSION}' operator-fixture)" = 2
