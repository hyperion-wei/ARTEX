package server

import "net"

// localIP 返回本机在局域网里可路由的 IPv4 地址。
//
// 用「UDP 拨向外部地址后看内核选了哪个本地地址」而不是枚举网卡：不发包、
// 不依赖外网连通性，多网卡时天然取默认路由那块，容器/隧道虚拟网卡一般也不会
// 被误报。探测失败再回退遍历接口地址取首个非回环 IPv4；仍拿不到返回空串，
// 由调用方以「未知」措辞兜底——通报不能因取不到 IP 而发送失败。
func localIP() string {
	if conn, err := net.Dial("udp", "8.8.8.8:80"); err == nil {
		defer conn.Close()
		if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok && addr.IP.To4() != nil {
			return addr.IP.String()
		}
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok || ipNet.IP.To4() == nil || ipNet.IP.IsLoopback() {
			continue
		}
		return ipNet.IP.String()
	}
	return ""
}
