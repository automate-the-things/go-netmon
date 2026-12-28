//go:build !unix

package cli

import "os"

// isPrivateDir reports false: the file mode does not say who can change dir.
func isPrivateDir(*os.Root) bool { return false }
