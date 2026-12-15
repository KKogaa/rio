package services

import (
	"context"

	"github.com/KKogaa/rio/internal/config"
	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/core/entities"
)

type RequestService struct {
	executor core.Executor
}

func NewRequestService() *RequestService {
	return &RequestService{
		executor: core.NewHTTPExecutor(config.DefaultConfig().Timeout),
	}
}

func (r *RequestService) MakeRequest(request entities.Request) (entities.Response, error) {
	return r.executor.Execute(context.Background(), request)
}
