package sandbox

import (
	"context"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/Dharshan2208/judex/internal/logutil"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/client"
)

const (
	sanitizeTimeout           = 5 * time.Second
	replaceCleanupTimeout     = 5 * time.Second
	replaceCreateTimeout      = 10 * time.Second
	defaultReplaceBaseDelay   = 200 * time.Millisecond
	defaultMaxReplaceAttempts = 3
	defaultMemoryBytes        = 256 * 1024 * 1024
	defaultNanoCPUs           = int64(1e9)
	defaultPidsLimit          = int64(64)
)

type PoolConfig struct {
	MemoryBytes int64
	NanoCPUs    int64
	PidsLimit   int64
}

type WarmContainer struct {
	ID       string
	Image    string
	Language string
}

type PoolManager struct {
	cli                *client.Client
	pools              map[string]chan *WarmContainer
	mu                 sync.RWMutex
	capacity           int
	resources          PoolConfig
	retryBaseDelay     time.Duration
	maxReplaceAttempts int
	done               chan struct{}
	closed             bool
	closeOnce          sync.Once
	wg                 sync.WaitGroup
}

func NewPoolManager(ctx context.Context, capacity int, languages map[string]string, opts ...PoolConfig) (*PoolManager, error) {
	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		return nil, err
	}
	pm, err := newPoolManagerWithClient(ctx, cli, capacity, languages, opts...)
	if err != nil {
		_ = cli.Close()
		return nil, err
	}
	return pm, nil
}

func newPoolManagerWithClient(ctx context.Context, cli *client.Client, capacity int, languages map[string]string, opts ...PoolConfig) (*PoolManager, error) {
	logutil.Info(ctx, "initializing container pool manager",
		"capacity", capacity,
	)

	res := PoolConfig{
		MemoryBytes: defaultMemoryBytes,
		NanoCPUs:    defaultNanoCPUs,
		PidsLimit:   defaultPidsLimit,
	}
	if len(opts) > 0 {
		if opts[0].MemoryBytes > 0 {
			res.MemoryBytes = opts[0].MemoryBytes
		}
		if opts[0].NanoCPUs > 0 {
			res.NanoCPUs = opts[0].NanoCPUs
		}
		if opts[0].PidsLimit > 0 {
			res.PidsLimit = opts[0].PidsLimit
		}
	}

	pm := &PoolManager{
		cli:       cli,
		pools:     make(map[string]chan *WarmContainer),
		capacity:  capacity,
		resources: res,
		done:      make(chan struct{}),
	}

	for lang, image := range languages {
		logutil.Info(ctx, "initializing warm pool",
			"language", lang,
			"image", image,
			"count", capacity,
		)
		pm.pools[lang] = make(chan *WarmContainer, capacity)
		for range capacity {
			c, err := pm.createWarmContainer(ctx, lang, image)
			if err != nil {
				pm.cleanupPools(ctx)
				return nil, fmt.Errorf("failed to create warm container for %s: %w", lang, err)
			}
			logutil.Debug(ctx, "warm container created",
				"container_id", c.ID,
				"language", lang,
				"image", image,
			)
			pm.pools[lang] <- c
		}
	}
	logutil.Info(ctx, "container pool manager initialized")

	return pm, nil
}

func (pm *PoolManager) createWarmContainer(ctx context.Context, lang, image string) (*WarmContainer, error) {
	logutil.Debug(ctx, "creating warm container",
		"language", lang,
		"image", image,
	)

	memBytes := pm.resources.MemoryBytes
	if memBytes <= 0 {
		memBytes = defaultMemoryBytes
	}
	nanoCPUs := pm.resources.NanoCPUs
	if nanoCPUs <= 0 {
		nanoCPUs = defaultNanoCPUs
	}
	pidsLimit := pm.resources.PidsLimit
	if pidsLimit <= 0 {
		pidsLimit = defaultPidsLimit
	}

	config := &container.Config{
		Image:      image,
		Cmd:        []string{"tail", "-f", "/dev/null"},
		User:       "1000",
		WorkingDir: "/workspace",
		Tty:        false,
	}

	hostConfig := &container.HostConfig{
		Resources: container.Resources{
			Memory:    memBytes,
			NanoCPUs:  nanoCPUs,
			PidsLimit: ptrInt64(pidsLimit),
		},
		NetworkMode: "none",
		CapDrop:     []string{"ALL"},
		SecurityOpt: []string{"no-new-privileges"},
	}

	resp, err := pm.cli.ContainerCreate(ctx, config, hostConfig, nil, nil, "")
	if err != nil {
		logutil.Error(ctx, "container create failed",
			"language", lang,
			"image", image,
			"error", err,
		)
		return nil, err
	}

	if err := pm.cli.ContainerStart(ctx, resp.ID, container.StartOptions{}); err != nil {
		logutil.Error(ctx, "container start failed",
			"container_id", resp.ID,
			"language", lang,
			"image", image,
			"error", err,
		)
		rmCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), replaceCleanupTimeout)
		defer cancel()
		if rmErr := pm.cli.ContainerRemove(rmCtx, resp.ID, container.RemoveOptions{Force: true}); rmErr != nil {
			logutil.Error(ctx, "failed to remove unstarted container",
				"container_id", resp.ID,
				"error", rmErr,
			)
		}
		return nil, err
	}

	logutil.Debug(ctx, "container started",
		"container_id", resp.ID,
		"language", lang,
		"image", image,
	)

	return &WarmContainer{ID: resp.ID, Language: lang, Image: image}, nil
}

func (pm *PoolManager) Acquire(ctx context.Context, lang string) (*WarmContainer, error) {
	logutil.Debug(ctx, "attempting to acquire container",
		"language", lang,
	)

	pm.mu.RLock()
	pool, ok := pm.pools[lang]
	closed := pm.closed
	pm.mu.RUnlock()

	if closed {
		return nil, fmt.Errorf("pool manager closed")
	}
	if !ok {
		logutil.Warn(ctx, "unsupported language for container acquisition",
			"language", lang,
		)
		return nil, fmt.Errorf("unsupported language %s", lang)
	}

	select {
	case c := <-pool:
		logutil.Debug(ctx, "container acquired from pool",
			"container_id", c.ID,
			"language", lang,
		)
		return c, nil

	case <-pm.done:
		return nil, fmt.Errorf("pool manager closed")

	case <-ctx.Done():
		logutil.Warn(ctx, "container acquisition cancelled or timed out",
			"language", lang,
			"error", ctx.Err(),
		)
		return nil, ctx.Err()
	}
}

func (pm *PoolManager) Release(ctx context.Context, c *WarmContainer) {
	logutil.Debug(ctx, "releasing container",
		"container_id", c.ID,
		"language", c.Language,
	)

	pm.mu.RLock()
	pool, ok := pm.pools[c.Language]
	closed := pm.closed
	pm.mu.RUnlock()

	if closed {
		pm.removeContainer(ctx, c.ID)
		return
	}
	if !ok {
		logutil.Warn(ctx, "unknown container pool on release",
			"container_id", c.ID,
			"language", c.Language,
		)
		return
	}

	if err := pm.Sanitize(ctx, c); err != nil {
		logutil.Warn(ctx, "sanitization failed, replacing container",
			"container_id", c.ID,
			"language", c.Language,
			"error", err,
		)
		pm.replaceContainer(ctx, c)
		return
	}

	logutil.Debug(ctx, "container sanitized",
		"container_id", c.ID,
		"language", c.Language,
	)
	pm.pushOrDiscard(ctx, pool, c)
}

func (pm *PoolManager) UploadCode(ctx context.Context, c *WarmContainer, filename, content string) error {
	return (&Sandbox{Container: c, Manager: pm}).UploadCode(ctx, filename, content)
}

func (pm *PoolManager) Execute(ctx context.Context, c *WarmContainer, command []string) Result {
	return (&Sandbox{Container: c, Manager: pm}).Execute(ctx, command)
}

func (pm *PoolManager) Sanitize(ctx context.Context, c *WarmContainer) error {
	logutil.Debug(ctx, "sanitizing container",
		"container_id", c.ID,
		"language", c.Language,
	)

	sanitizeCtx, cancel := context.WithTimeout(ctx, sanitizeTimeout)
	defer cancel()

	execConfig := container.ExecOptions{
		User:         "root",
		Cmd:          []string{"sh", "-c", "pkill -u 1000 || true; find /workspace /tmp -mindepth 1 -delete"},
		AttachStdout: true,
		AttachStderr: true,
	}

	exec, err := pm.cli.ContainerExecCreate(sanitizeCtx, c.ID, execConfig)
	if err != nil {
		logutil.Error(sanitizeCtx, "failed to create sanitization exec",
			"container_id", c.ID,
			"language", c.Language,
			"error", err,
		)
		return err
	}

	attachResp, err := pm.cli.ContainerExecAttach(sanitizeCtx, exec.ID, container.ExecAttachOptions{})
	if err != nil {
		logutil.Error(sanitizeCtx, "failed to attach to sanitization exec",
			"container_id", c.ID,
			"language", c.Language,
			"error", err,
		)
		return err
	}

	var closeOnce sync.Once
	closeAttach := func() { closeOnce.Do(attachResp.Close) }
	defer closeAttach()

	copyDone := make(chan error, 1)
	go func() {
		_, copyErr := io.Copy(io.Discard, attachResp.Reader)
		copyDone <- copyErr
	}()

	select {
	case <-sanitizeCtx.Done():
		closeAttach()
		<-copyDone
		logutil.Error(sanitizeCtx, "sanitization timed out or cancelled",
			"container_id", c.ID,
			"language", c.Language,
			"error", sanitizeCtx.Err(),
		)
		return sanitizeCtx.Err()
	case copyErr := <-copyDone:
		if copyErr != nil {
			logutil.Error(sanitizeCtx, "failed to read sanitization output",
				"container_id", c.ID,
				"language", c.Language,
				"error", copyErr,
			)
			return copyErr
		}
	}

	inspectResp, err := pm.cli.ContainerExecInspect(sanitizeCtx, exec.ID)
	if err != nil {
		logutil.Error(sanitizeCtx, "failed to inspect sanitization exec",
			"container_id", c.ID,
			"language", c.Language,
			"error", err,
		)
		return err
	}

	if inspectResp.ExitCode != 0 {
		err := fmt.Errorf("sanitization exited with code %d", inspectResp.ExitCode)
		logutil.Error(sanitizeCtx, "sanitization command failed",
			"container_id", c.ID,
			"language", c.Language,
			"exit_code", inspectResp.ExitCode,
		)
		return err
	}

	return nil
}

func (pm *PoolManager) Close(ctx context.Context) error {
	pm.closeOnce.Do(func() {
		pm.mu.Lock()
		pm.closed = true
		if pm.done != nil {
			close(pm.done)
		}
		pm.mu.Unlock()
	})

	pm.wg.Wait()

	pm.mu.Lock()
	for _, pool := range pm.pools {
		pm.drainPool(ctx, pool)
	}
	pm.mu.Unlock()

	if pm.cli != nil {
		return pm.cli.Close()
	}
	return nil
}

func (pm *PoolManager) drainPool(ctx context.Context, pool chan *WarmContainer) {
	for {
		select {
		case c, ok := <-pool:
			if !ok {
				return
			}
			pm.removeContainer(ctx, c.ID)
		default:
			return
		}
	}
}

func (pm *PoolManager) isClosed() bool {
	pm.mu.RLock()
	closed := pm.closed
	pm.mu.RUnlock()
	return closed
}

func (pm *PoolManager) replaceContainer(ctx context.Context, c *WarmContainer) {
	logutil.Warn(ctx, "replacing container",
		"old_container_id", c.ID,
		"language", c.Language,
	)

	pm.removeContainer(ctx, c.ID)

	pm.mu.RLock()
	pool, ok := pm.pools[c.Language]
	closed := pm.closed
	pm.mu.RUnlock()
	if !ok || closed {
		return
	}

	baseDelay := pm.retryBaseDelay
	if baseDelay <= 0 {
		baseDelay = defaultReplaceBaseDelay
	}
	maxAttempts := pm.maxReplaceAttempts
	if maxAttempts <= 0 {
		maxAttempts = defaultMaxReplaceAttempts
	}

	for attempt := 0; attempt < maxAttempts; attempt++ {
		if attempt > 0 {
			delay := baseDelay << (attempt - 1)
			timer := time.NewTimer(delay)
			select {
			case <-timer.C:
			case <-pm.done:
				timer.Stop()
				return
			case <-ctx.Done():
				timer.Stop()
				return
			}
		}

		newC, err := pm.createWarmContainerWithTimeout(ctx, c.Language, c.Image)
		if err == nil {
			pm.pushOrDiscard(ctx, pool, newC)
			return
		}
		logutil.Error(ctx, "failed to replace container",
			"language", c.Language,
			"attempt", attempt+1,
			"error", err,
		)
	}

	pm.mu.RLock()
	if pm.closed {
		pm.mu.RUnlock()
		return
	}
	pm.wg.Add(1)
	pm.mu.RUnlock()

	go func() {
		defer pm.wg.Done()
		pm.replenishLoop(ctx, pool, c.Language, c.Image, baseDelay*25)
	}()
}

func (pm *PoolManager) replenishLoop(ctx context.Context, pool chan *WarmContainer, lang, image string, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-pm.done:
			return
		case <-ctx.Done():
			return
		case <-ticker.C:
			if pm.isClosed() {
				return
			}
			newC, err := pm.createWarmContainerWithTimeout(ctx, lang, image)
			if err != nil {
				logutil.Error(ctx, "background container replacement failed",
					"language", lang,
					"error", err,
				)
				continue
			}
			pm.pushOrDiscard(ctx, pool, newC)
			return
		}
	}
}

func (pm *PoolManager) createWarmContainerWithTimeout(ctx context.Context, lang, image string) (*WarmContainer, error) {
	attemptCtx, cancel := context.WithTimeout(ctx, replaceCreateTimeout)
	defer cancel()
	return pm.createWarmContainer(attemptCtx, lang, image)
}

func (pm *PoolManager) pushOrDiscard(ctx context.Context, pool chan *WarmContainer, c *WarmContainer) {
	if pm.isClosed() {
		pm.removeContainer(context.WithoutCancel(ctx), c.ID)
		return
	}
	select {
	case pool <- c:
		logutil.Info(ctx, "new container added to pool",
			"container_id", c.ID,
			"language", c.Language,
		)
	case <-pm.done:
		pm.removeContainer(context.WithoutCancel(ctx), c.ID)
	case <-ctx.Done():
		pm.removeContainer(context.WithoutCancel(ctx), c.ID)
	}
}

func (pm *PoolManager) removeContainer(ctx context.Context, id string) {
	rmCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), replaceCleanupTimeout)
	defer cancel()

	logutil.Debug(ctx, "killing old container",
		"container_id", id,
	)
	if err := pm.cli.ContainerKill(rmCtx, id, "SIGKILL"); err != nil {
		logutil.Debug(ctx, "kill container failed",
			"container_id", id,
			"error", err,
		)
	}

	logutil.Debug(ctx, "removing old container",
		"container_id", id,
	)
	if err := pm.cli.ContainerRemove(rmCtx, id, container.RemoveOptions{Force: true}); err != nil {
		logutil.Warn(ctx, "remove container failed",
			"container_id", id,
			"error", err,
		)
		return
	}
	logutil.Info(ctx, "old container removed",
		"container_id", id,
	)
}

func (pm *PoolManager) cleanupPools(ctx context.Context) {
	for _, pool := range pm.pools {
		pm.drainPool(ctx, pool)
	}
}

func ptrInt64(i int64) *int64 { return &i }
