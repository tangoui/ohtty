//go:build !darwin

package credentials

type unsupported struct{}

func System(_ string, _ ...string) Store        { return unsupported{} }
func (unsupported) Read(string) (string, error) { return "", ErrUnavailable }
func (unsupported) Save(string, string) error   { return ErrUnavailable }
func (unsupported) Delete(string) error         { return ErrUnavailable }
