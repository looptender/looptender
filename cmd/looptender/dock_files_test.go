package main

import "os"

func dockFileForTest(name string) ([]byte, error) { return os.ReadFile(name) }
