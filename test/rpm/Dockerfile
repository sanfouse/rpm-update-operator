FROM rpm-update-operator:dev AS operator
FROM almalinux:9
RUN dnf -y install rpm-build createrepo_c dnf-plugins-core && dnf clean all
COPY --from=operator /operator /operator
COPY fixture.spec test.sh /test/
ENTRYPOINT ["bash", "/test/test.sh"]
