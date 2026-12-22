package service

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/Ferrymania/nook/internal/model"
)

func TestScanProbePerVersionWithSharedNFO(t *testing.T) {
	ctx := t.Context()
	sc, repos := newScannerTestEnv(t)
	lib := model.Library{Name: "Movies", Path: t.TempDir(), Type: "movie", Enabled: true, AutoProbe: true,
		ScrapeSettings: &model.LibraryScrapeSettings{AutoOnScan: false}}
	require.NoError(t, repos.Library.Create(ctx, &lib))
	probes := NewMediaProbeService(zap.NewNop(), repos, nil)
	stub := &stubProber{result: chapterProbeResult()}
	stub.result.SizeBytes = 123456789
	probes.probe = stub
	sc.onNewMediaProbe = probes.enqueueScanProbe

	dir := filepath.Join(lib.Path, "Movie (2025)")
	require.NoError(t, os.Mkdir(dir, 0o700))
	write := func(name, data string) string {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, []byte(data), 0o600))
		return path
	}
	write("Movie.iTunes.nfo", "<movie><title>Movie</title><year>2025</year><tmdbid>1234</tmdbid></movie>")
	write("Movie.iTunes.strm", "https://example.test/first.mkv")
	res, err := sc.ScanLibrary(ctx, lib.ID)
	require.NoError(t, err)
	require.Equal(t, 1, res.Added)
	second := write("Movie.AMZN.strm", "https://example.test/second.mkv")
	added, err := sc.IngestPath(ctx, lib.ID, second)
	require.NoError(t, err)
	require.True(t, added)
	_, err = sc.ScanLibrary(ctx, lib.ID)
	require.NoError(t, err)
	require.Len(t, probes.scanPending, 2, "only the two new files should be queued")
	require.Zero(t, stub.callCount(), "scanning must not wait for ffprobe")

	workerCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		probes.runScanProbes(workerCtx)
	}()
	defer func() { cancel(); <-done }()
	require.Eventually(t, func() bool {
		var n int64
		return repos.DB.Model(&model.MediaProbe{}).Count(&n).Error == nil && n == 2
	}, 5*time.Second, 10*time.Millisecond)
	require.Equal(t, "https://example.test/second.mkv", stub.lastInput().Source)
	_, err = sc.ScanLibrary(ctx, lib.ID)
	require.NoError(t, err)
	var versions []model.Media
	require.NoError(t, repos.DB.Find(&versions).Error)
	require.Len(t, versions, 2)
	for _, m := range versions {
		require.Equal(t, "matched", m.ScrapeStatus)
		require.Equal(t, 1234, m.TMDbID)
		require.Equal(t, "hevc", m.VideoCodec)
		require.Equal(t, 2160, m.Height)
		require.Equal(t, stub.result.SizeBytes, m.SizeBytes)
		require.NoError(t, probes.Ensure(ctx, &m))
	}
	require.Equal(t, 2, stub.callCount(), "other triggers must reuse the per-file probe cache")
}

func TestScanProbeRespectsLibraryOptOut(t *testing.T) {
	ctx := t.Context()
	sc, repos := newScannerTestEnv(t)
	lib := model.Library{Name: "Movies", Path: t.TempDir(), Type: "movie", Enabled: true}
	require.NoError(t, repos.Library.Create(ctx, &lib))
	probes := NewMediaProbeService(zap.NewNop(), repos, nil)
	stub := &stubProber{result: chapterProbeResult()}
	probes.probe = stub
	sc.onNewMediaProbe = probes.enqueueScanProbe
	path := filepath.Join(lib.Path, "Movie.strm")
	require.NoError(t, os.WriteFile(path, []byte("https://example.test/movie.mkv"), 0o600))
	_, err := sc.IngestPath(ctx, lib.ID, path)
	require.NoError(t, err)
	require.Empty(t, probes.scanPending)

	require.NoError(t, repos.DB.Model(&lib).Update("auto_probe", true).Error)
	local := filepath.Join(lib.Path, "Local.mkv")
	require.NoError(t, os.WriteFile(local, []byte("video"), 0o600))
	_, err = sc.IngestPath(ctx, lib.ID, local)
	require.NoError(t, err)
	require.Len(t, probes.scanPending, 1)
	require.NoError(t, repos.DB.Model(&lib).Update("auto_probe", false).Error)
	require.NoError(t, probes.probeOnScan(ctx, probes.scanPending[0]))
	require.Zero(t, stub.callCount(), "turning off auto-probe must also skip queued files")
}

func TestScanProbeDuringEpisodeFill(t *testing.T) {
	probes, repos, m := newProbeFixture(t)
	probes.probe = &stubProber{result: chapterProbeResult()}
	// The scraper read this episode before probing finished.
	var before model.Media
	require.NoError(t, repos.DB.First(&before, "id = ?", m.ID).Error)
	require.NoError(t, probes.Ensure(t.Context(), m))
	updates := tmdbEpisodeMetadataUpdates(&before, &TMDbEpisodeDetails{Name: "Pilot", Runtime: 24}, 0, ScrapeOptions{})
	result := repos.DB.Model(&model.Media{}).Where("id = ? AND updated_at = ?", m.ID, before.UpdatedAt).Updates(updates)
	require.NoError(t, result.Error)
	require.EqualValues(t, 1, result.RowsAffected)
	after, err := repos.Media.FindByID(t.Context(), m.ID)
	require.NoError(t, err)
	require.Equal(t, "Pilot", after.EpisodeTitle)
	require.Equal(t, 1451, after.DurationSec)
}
