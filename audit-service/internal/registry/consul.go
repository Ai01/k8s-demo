// Package registry registers the service with Consul for discovery.
package registry

import (
	"fmt"
	"log/slog"
	"net"

	consulapi "github.com/hashicorp/consul/api"
)

// Register adds the service to Consul with an HTTP health check and returns
// a deregister function for graceful shutdown.
func Register(consulAddr, serviceName, hostIP string, port int, logger *slog.Logger) (func(), error) {
	client, err := consulapi.NewClient(&consulapi.Config{Address: consulAddr, Scheme: "http"})
	if err != nil {
		return nil, fmt.Errorf("create consul client: %w", err)
	}

	if hostIP == "" {
		hostIP = detectHostIP()
	}
	serviceID := fmt.Sprintf("%s-%s-%d", serviceName, hostIP, port)

	reg := &consulapi.AgentServiceRegistration{
		ID:      serviceID,
		Name:    serviceName,
		Port:    port,
		Address: hostIP,
		Tags:    []string{"v1"},
		Check: &consulapi.AgentServiceCheck{
			HTTP:                           fmt.Sprintf("http://%s:%d/healthz", hostIP, port),
			Interval:                       "10s",
			Timeout:                        "2s",
			DeregisterCriticalServiceAfter: "30s",
		},
	}

	if err := client.Agent().ServiceRegister(reg); err != nil {
		return nil, fmt.Errorf("consul service register: %w", err)
	}
	logger.Info("registered with consul", "service", serviceName, "id", serviceID)

	deregister := func() {
		if err := client.Agent().ServiceDeregister(serviceID); err != nil {
			logger.Warn("consul service deregister failed", "id", serviceID, "error", err)
		} else {
			logger.Info("deregistered from consul", "id", serviceID)
		}
	}
	return deregister, nil
}

// detectHostIP returns the first non-loopback IPv4 address, or 127.0.0.1.
func detectHostIP() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return "127.0.0.1"
	}
	for _, a := range addrs {
		if ipnet, ok := a.(*net.IPNet); ok && !ipnet.IP.IsLoopback() {
			if ip4 := ipnet.IP.To4(); ip4 != nil {
				return ip4.String()
			}
		}
	}
	return "127.0.0.1"
}
