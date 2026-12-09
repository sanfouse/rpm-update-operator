# rpm-update-operator

Оператор Kubernetes на Go 1.27.4 проверяет обновления RPM на Linux-узлах и обновляет указанный пакет. Каждый запрос — отдельный ресурс `PackageUpdate`.

## Установка

Нужен кластер с RPM, DNF 4, плагином `needs-restarting` и systemd на узлах. Для РЕД ОС 8 подойдёт [кластер с containerd](https://redos.red-soft.ru/base/redos-8_0/8_0-administation/8_0-containers/8_0-kubernetes/8_0-kubernetes-containerd/).

Укажите адрес образа в своём реестре. Команды ниже собирают образ для x86-64 и устанавливают оператор и kured в текущий кластер.

```sh
export IMAGE=registry.example.org/team/rpm-update-operator:v1
docker buildx build --platform linux/amd64 -t "$IMAGE" --push .
kubectl apply -k config/kured
kubectl kustomize config | sed "s|rpm-update-operator:dev|$IMAGE|g" | kubectl apply -f -
kubectl -n kube-system rollout status ds/kured
kubectl -n rpm-maintenance rollout status deploy/rpm-operator
```

## Использование

Для проверки всех узлов выполните первую команду. Для проверки одного узла задайте `spec.nodeName` в [примере проверки](examples/scan.yaml).

```sh
kubectl create -f examples/scan.yaml
kubectl get pu -o yaml
```

Для обновления укажите узел и пакет в [examples/update.yaml](examples/update.yaml). Без `nodeName` пакет обновится на всех Linux-узлах.

```sh
kubectl create -f examples/update.yaml
kubectl get pu -o yaml
```

Если при выборе всех узлов нет ни одного Linux-узла, запрос завершается со статусом `Failed` и пустым списком результатов.

В `status.nodes` записаны результат, версии до и после обновления и код завершения. Код `100` при проверке означает, что доступны обновления. Причина ошибки указана в `message`, запрос на перезагрузку — в `rebootRequested`.

## Устройство

[Reconcile](internal/controller/packageupdate_controller.go) последовательно создаёт на узлах одноразовые Pod. Каждый запускает RPM и DNF через `nsenter` и возвращает результат контроллеру. Для этого нужны `privileged` и `hostPID`, поэтому создавать запросы должны администраторы узлов.

На запуск каждого worker отводится 10 минут. Если Pod остаётся в `Pending`, контроллер удаляет его, записывает ошибку узла (например, `ImagePullBackOff`) и переходит к следующему. При старте worker сам проверяет срок запуска, поэтому часы на узлах должны быть синхронизированы. Время выполнения начатого обновления не ограничено.

Если после обновления `dnf needs-restarting -r` требует перезагрузки, Pod создаёт сигнальный файл. [kured](https://kured.dev/docs/) выводит узлы из работы по одному, учитывает PodDisruptionBudget и после перезагрузки возвращает узел в работу.

[Типы API](api/v1alpha1/packageupdate_types.go) и контроллер созданы через Kubebuilder. Команда `make generate manifests` обновляет DeepCopy, [CRD](config/crd/bases/maintenance.example.org_packageupdates.yaml) и [RBAC](config/rbac/role.yaml).

## Локальная проверка

В AlmaLinux 9 проверены обновление RPM и ошибка зависимости. В kind проверены два узла, рестарт контроллера и блокировка эвакуации через PDB. В kind команды DNF, RPM и перезагрузки заменены тестовыми. На РЕД ОС оператор не запускался.

```sh
go test ./... && go vet ./...
docker build -t rpm-update-operator:dev .
docker build -t rpm-update-test:local test/rpm
docker run --rm --privileged rpm-update-test:local

export KUBECONFIG="$(mktemp -d)/kubeconfig"
kind create cluster --name rpm-update-test --config test/kind/cluster.yaml --image kindest/node:v1.37.0 --wait 180s
docker pull ghcr.io/kubereboot/kured:1.23.0
bash test/kind/test.sh
kind delete cluster --name rpm-update-test
```
