# 被诊断主机镜像：Debian + openssh-server（仅公钥登录 root）
#
# 用途：给「扁鹊」诊断链路当一台真实 Linux 主机（可 SSH、可注入真实故障）。
# 选 Debian bookworm：apt 源可用、systemd 工具齐全、openssh-server 官方包齐全。
FROM docker.m.daocloud.io/library/golang:1.27-bookworm

RUN apt-get update && apt-get install -y --no-install-recommends \
        openssh-server procps coreutils util-linux \
    && rm -rf /var/lib/apt/lists/* \
    && mkdir -p /var/run/sshd /root/.ssh \
    && chmod 700 /root/.ssh \
    && sed -i 's/^#\?PermitRootLogin.*/PermitRootLogin prohibit-password/' /etc/ssh/sshd_config \
    && sed -i 's/^#\?PasswordAuthentication.*/PasswordAuthentication no/' /etc/ssh/sshd_config \
    && sed -i 's/^#\?PubkeyAuthentication.*/PubkeyAuthentication yes/' /etc/ssh/sshd_config \
    && ssh-keygen -A

# 平台用公钥（由 run-diag-docker.sh 生成后 COPY 进来）
COPY id_rsa.pub /root/.ssh/authorized_keys
RUN chmod 600 /root/.ssh/authorized_keys

EXPOSE 22
CMD ["/usr/sbin/sshd", "-D", "-e"]
