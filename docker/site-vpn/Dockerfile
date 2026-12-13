FROM alpine:3.23
RUN apk add --no-cache ca-certificates openvpn
COPY site-vpn-connector /usr/local/bin/site-vpn-connector
ENTRYPOINT ["/usr/local/bin/site-vpn-connector"]
