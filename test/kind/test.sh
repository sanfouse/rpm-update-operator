set -euo pipefail
cluster=rpm-update-test
k() { kubectl --context "kind-$cluster" "$@"; }
worker="$cluster-worker"
until_ok() {
  for ((i=0; i<120; i++)); do
    if "$@"; then return 0; fi
    sleep 1
  done
  echo "Timed out: $*" >&2
  return 1
}

kind load docker-image rpm-update-operator:dev ghcr.io/kubereboot/kured:1.23.0 --name "$cluster"
for node in $(kind get nodes --name "$cluster"); do
  for command in rpm dnf; do
    docker cp "test/kind/$command" "$node:/usr/local/bin/$command"
    docker exec "$node" chmod 755 "/usr/local/bin/$command"
  done
  docker exec "$node" sh -c 'echo 1 >/run/rpm-test-version'
done

k apply -k config
k wait crd/packageupdates.maintenance.example.org --for=condition=Established --timeout=60s
k apply -k test/kind
k -n rpm-maintenance rollout status deploy/rpm-operator --timeout=180s
k -n kube-system rollout status ds/kured --timeout=180s

scan=$(k create -f examples/scan.yaml -o name)
k wait "$scan" --for='jsonpath={.status.phase}=Succeeded' --timeout=180s
test "$(k get "$scan" -o jsonpath='{range .status.nodes[*]}{.outcome}:{.exitCode}{" "}{end}')" = 'UpdatesAvailable:100 UpdatesAvailable:100 '

k apply -f test/kind/workload.yaml
k rollout status deploy/eviction-test --timeout=90s
k wait pdb/eviction-test --for='jsonpath={.status.currentHealthy}=1' --timeout=60s
pod=$(k get pod -l app=eviction-test -o jsonpath='{.items[0].metadata.name}')
test "$(k get pod "$pod" -o jsonpath='{.spec.nodeName}')" = "$worker"
update=$(sed -e "s/worker-1/$worker/" -e 's/packageName: tar/packageName: operator-fixture/' examples/update.yaml | k create -f - -o name)
until_ok docker exec "$worker" test -f /run/rpm-test-calls
k wait "$update" --for=jsonpath='{.status.podUID}' --timeout=60s
uid=$(k get "$update" -o jsonpath='{.status.podUID}')
k -n rpm-maintenance rollout restart deploy/rpm-operator
k -n rpm-maintenance rollout status deploy/rpm-operator --timeout=120s
test "$(k get "$update" -o jsonpath='{.status.podUID}')" = "$uid"
docker exec "$worker" touch /run/rpm-test-continue
k wait "$update" --for='jsonpath={.status.phase}=Succeeded' --timeout=120s
test "$(k get "$update" -o jsonpath='{range .status.nodes[*]}{.name}:{.outcome}:{.exitCode}:{.rebootRequested}{" "}{end}')" = "$worker:Updated:0:true "
test "$(docker exec "$worker" cat /run/rpm-test-calls)" = upgrade

k wait "node/$worker" --for='jsonpath={.spec.unschedulable}=true' --timeout=90s
kured=$(k -n kube-system get pods -l name=kured --field-selector "spec.nodeName=$worker" -o name)
pdb_blocked() {
  k -n kube-system logs "$kured" | grep -i 'disruption budget' >/dev/null
}
until_ok pdb_blocked
k get "pod/$pod" >/dev/null
docker exec "$worker" test ! -e /run/rpm-test-reboot
k delete pdb eviction-test
until_ok docker exec "$worker" test -e /run/rpm-test-reboot
k wait "pod/$pod" --for=delete --timeout=60s
k rollout status deploy/eviction-test --timeout=90s
test "$(k get pod -l app=eviction-test -o jsonpath='{.items[0].spec.nodeName}')" = "$cluster-control-plane"
k get "$scan" "$update" -o yaml
