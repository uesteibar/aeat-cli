# A machine for the system scenarios: Arch Linux with systemd as PID 1 and a
# software TPM. Built as aeat-sys-base by go run ./test/system. The binaries
# of the checkout are copied into each container, not into the image.
FROM archlinux:latest
RUN pacman -Syu --noconfirm --needed swtpm tpm2-tools tpm2-tss sudo curl && pacman -Scc --noconfirm
COPY swtpm.service /etc/systemd/system/swtpm.service
COPY swtpm.conf /etc/systemd/system.conf.d/swtpm.conf
# The masked units always fail in a container: no console for firstboot,
# and no kernel file systems to mount. Docker configures the network before
# systemd starts, so systemd-networkd-wait-online would wait for links that
# networkd never manages, for two minutes, before network-online.target.
RUN systemctl enable swtpm.service \
 && systemctl mask systemd-firstboot.service proc-sys-fs-binfmt_misc.automount \
      sys-kernel-config.mount sys-kernel-debug.mount sys-kernel-tracing.mount \
      systemd-networkd-wait-online.service \
 && mkdir -p /opt/aeat-sys \
 && useradd --create-home --shell /bin/bash agent \
 && useradd --create-home --shell /bin/bash bob
STOPSIGNAL SIGRTMIN+3
CMD ["/usr/lib/systemd/systemd"]
