package methodcheck

// MintedDefsForTest exposes the unexported mintedDefs to the external twin-agreement test
// (minting_twin_test.go), the only reader outside this package.
func MintedDefsForTest(c ServiceContract) map[string]bool { return mintedDefs(c) }
