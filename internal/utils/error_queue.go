package tools

import "sync"

type ErrorQueue struct{
	errors []ErrorRecord
	concurrencyAccessSwitch sync.Mutex
}
type ErrorRecord struct{
	path string
}
	