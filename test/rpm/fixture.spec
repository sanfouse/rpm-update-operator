Name: operator-fixture
Version: %{pkgver}
Release: 1
Summary: Local RPM for the operator test
License: MIT
BuildArch: noarch
%if %{pkgver} == 3
Requires: unavailable-fixture-dependency
%endif

%description
RPM transaction fixture.

%install
mkdir -p %{buildroot}/usr/share/operator-fixture
echo %{version} > %{buildroot}/usr/share/operator-fixture/version

%files
/usr/share/operator-fixture/version
