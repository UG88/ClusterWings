package kubernetes

import "github.com/pterodactyl/wings/remote"

type Metadata struct {
	Image string
	Stop  remote.ProcessStopConfiguration
}
