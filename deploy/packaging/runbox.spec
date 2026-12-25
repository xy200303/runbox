Name:           runbox
Version:        %{version}
Release:        1%{?dist}
Summary:        Runbox host container pool daemon and CLI
License:        MIT
URL:            https://runbox.xyun.dev

%description
Host daemon (runboxd) and operations CLI (runbox) managing 3-tier Linux sandbox
containers, bare-disk fast file channels, and zero-dependency clusters for AI agents.

%install
mkdir -p %{buildroot}/usr/bin
mkdir -p %{buildroot}/lib/systemd/system
mkdir -p %{buildroot}/etc/runbox
mkdir -p %{buildroot}/var/lib/runbox/state
mkdir -p %{buildroot}/var/lib/runbox/workspaces
install -m 0755 %{_sourcedir}/runbox %{buildroot}/usr/bin/runbox
install -m 0755 %{_sourcedir}/runboxd %{buildroot}/usr/bin/runboxd
install -m 0644 %{_sourcedir}/runboxd.service %{buildroot}/lib/systemd/system/runboxd.service
install -m 0600 %{_sourcedir}/runboxd.env %{buildroot}/etc/runbox/runboxd.env

%post -f %{_sourcedir}/postinst.sh

%preun -f %{_sourcedir}/prerm.sh

%files
%attr(0755,root,root) /usr/bin/runbox
%attr(0755,root,root) /usr/bin/runboxd
%attr(0644,root,root) /lib/systemd/system/runboxd.service
%dir %attr(0750,root,root) /etc/runbox
%config(noreplace) %attr(0600,root,root) /etc/runbox/runboxd.env
%dir %attr(0755,root,root) /var/lib/runbox
%dir %attr(0700,root,root) /var/lib/runbox/state
%dir %attr(0711,root,root) /var/lib/runbox/workspaces
