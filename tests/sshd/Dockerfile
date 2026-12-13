FROM alpine:3.22
RUN apk add --no-cache openssh openssh-sftp-server procps vim \
 && adduser -D -s /bin/sh tester \
 && ssh-keygen -A \
 && sed -i 's/^AllowTcpForwarding no/AllowTcpForwarding yes/' /etc/ssh/sshd_config \
 && printf '\nPasswordAuthentication yes\nPermitRootLogin no\nMaxSessions 6\nLogLevel ERROR\n' >> /etc/ssh/sshd_config
EXPOSE 22
CMD ["/usr/sbin/sshd", "-D", "-e"]
