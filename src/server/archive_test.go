package server

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestAppStateSendError(t *testing.T) {
	t.Run("a session without app state keys is a precondition", func(t *testing.T) {
		err := appStateSendError(errors.New("no app state keys found, creating app state keys is not yet supported"))

		assert.Equal(t, codes.FailedPrecondition, status.Code(err))
	})

	t.Run("any other failure keeps its error", func(t *testing.T) {
		boom := errors.New("server returned error updating app state")

		assert.Same(t, boom, appStateSendError(boom))
	})
}
