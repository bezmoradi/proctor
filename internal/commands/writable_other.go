//go:build !unix

package commands

import "errors"

func folderWritable(string) error {
	return errors.New("Proctor can tell whether a folder can be written only on a Unix system")
}
