package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/simdfast"
	"github.com/monstercameron/GoWebFrameWerks/parallel"
)

func putU16LE(b []byte, v uint16) {
	b[0] = byte(v)
	b[1] = byte(v >> 8)
}

func u16LE(b []byte) uint16 {
	return uint16(b[0]) | uint16(b[1])<<8
}

func putU32LE(b []byte, v uint32) {
	b[0] = byte(v)
	b[1] = byte(v >> 8)
	b[2] = byte(v >> 16)
	b[3] = byte(v >> 24)
}

func u32LE(b []byte) uint32 {
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
}

func putU64LE(b []byte, v uint64) {
	b[0] = byte(v)
	b[1] = byte(v >> 8)
	b[2] = byte(v >> 16)
	b[3] = byte(v >> 24)
	b[4] = byte(v >> 32)
	b[5] = byte(v >> 40)
	b[6] = byte(v >> 48)
	b[7] = byte(v >> 56)
}

func u64LE(b []byte) uint64 {
	return uint64(b[0]) | uint64(b[1])<<8 | uint64(b[2])<<16 | uint64(b[3])<<24 |
		uint64(b[4])<<32 | uint64(b[5])<<40 | uint64(b[6])<<48 | uint64(b[7])<<56
}

// ScaleReg holds all zero-reflection binary-wire parallel tasks shared between
// the main UI thread and same-binary Web Workers.
var ScaleReg = parallel.NewRegistry()

var (
	sectorNames     = [...]string{"CORE", "EDGE", "LEDGER", "RISK", "AI-INF", "SETTLE"}
	sectorLower     = [...]string{"core", "edge", "ledger", "risk", "ai-inf", "settle"}
	severityNames   = [...]string{"OK", "WARN", "DEGRADED", "CRIT"}
	severityLower   = [...]string{"ok", "warn", "degraded", "crit"}
	regionNames     = [...]string{"US-EAST", "EU-WEST", "AP-SOUTH", "US-WEST"}
	regionLower     = [...]string{"us-east", "eu-west", "ap-south", "us-west"}
	symbolNames     = [...]string{"NVDA", "AAPL", "MSFT", "GOOG", "AMZN", "META", "AVGO", "AMD", "TSM", "ASML", "PLTR", "SNOW", "NET", "CRWD", "DDOG", "MDB"}
	symbolLower     = [...]string{"nvda", "aapl", "msft", "goog", "amzn", "meta", "avgo", "amd", "tsm", "asml", "pltr", "snow", "net", "crwd", "ddog", "mdb"}
	sortModeLabels  = [...]string{"ID Asc", "Latency Desc", "Volume Desc"}
	defaultPageSize = uint32(500)
)

const (
	// SortByID orders workers by ID.
	SortByID uint8 = 0
	// SortByLatencyDesc orders workers by latency, highest first.
	SortByLatencyDesc uint8 = 1
	// SortByVolumeDesc orders workers by volume, highest first.
	SortByVolumeDesc uint8 = 2

	histBucketCount = 24
	fineBinCount    = histBucketCount * 10
	maxSyntheticLat = 12000
	maxSyntheticVol = 20000
)

// RowRecord is a compact, pointer-free value type representing one visible row
// returned from the worker-resident dataset. Holding a 500-row window on the
// main thread allocates ~0.08 MiB instead of a 100k-pointer heap graph.
type RowRecord struct {
	ID         uint32
	Sector     uint8
	Severity   uint8
	Region     uint8
	Symbol     uint8
	PriceCents uint32
	Volume     uint32
	LatencyUs  uint32
	Checksum   uint32
}

// QueryRequest describes a worker-side scan, filter, sort, and window slice.
type QueryRequest struct {
	TotalRows      uint32
	SectorFilter   int32 // -1 = ALL
	SeverityFilter int32 // -1 = ALL
	WindowOffset   uint32
	WindowLimit    uint32
	SortMode       uint8
	Search         string
}

// QueryResponse carries summary statistics, a 24-bucket latency histogram, and
// ONLY the compact visible window of rows back to the main thread.
type QueryResponse struct {
	TotalRows    uint32
	MatchedCount uint32
	WindowOffset uint32
	MinLatUs     uint32
	MaxLatUs     uint32
	AvgLatUs     uint32
	P95LatUs     uint32
	CritCount    uint32
	WarnCount    uint32
	WorkerUs     uint32
	Histogram    [histBucketCount]uint32
	Rows         []RowRecord
}

// ComputeChunkReq describes one deterministic multi-core benchmark work unit.
type ComputeChunkReq struct {
	ChunkID uint32
	Start   uint32
	Count   uint32
	Rounds  uint32
}

// ComputeChunkResp carries deterministic verification results from one worker chunk.
type ComputeChunkResp struct {
	ChunkID    uint32
	PrimeCount uint32
	Hash       uint64
	Checksum   uint64
	WorkerUs   uint32
}

// workerDataset stores 100,000 synthetic records in flat, pointer-free arrays
// (Struct-of-Arrays). Because none of these slices contain Go pointers, the Go
// garbage collector marks them noscan (O(1) GC trace cost).
type workerDataset struct {
	size       int
	sector     []uint8
	severity   []uint8
	region     []uint8
	symbol     []uint8
	priceCents []uint32
	volume     []uint32
	latencyUs  []uint32
	checksum   []uint32
}

var (
	datasetCacheMu sync.Mutex
	datasetCache   = make(map[int]*workerDataset)
)

func getWorkerDataset(size int) *workerDataset {
	if size < 1000 {
		size = 1000
	}
	if size > 100000 {
		size = 100000
	}

	datasetCacheMu.Lock()
	ds := datasetCache[size]
	datasetCacheMu.Unlock()
	if ds != nil {
		return ds
	}

	built := buildFlatDataset(size)

	datasetCacheMu.Lock()
	if existing := datasetCache[size]; existing != nil {
		datasetCacheMu.Unlock()
		return existing
	}
	datasetCache[size] = built
	datasetCacheMu.Unlock()
	return built
}

func splitmix64(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}

func buildFlatDataset(size int) *workerDataset {
	ds := &workerDataset{
		size:       size,
		sector:     make([]uint8, size),
		severity:   make([]uint8, size),
		region:     make([]uint8, size),
		symbol:     make([]uint8, size),
		priceCents: make([]uint32, size),
		volume:     make([]uint32, size),
		latencyUs:  make([]uint32, size),
		checksum:   make([]uint32, size),
	}

	for i := 0; i < size; i++ {
		h := splitmix64(uint64(i+1) * 0x517cc1b727220a95)
		h2 := splitmix64(h ^ 0xa0761d6478bd642f)

		sec := uint8(h % uint64(len(sectorNames)))
		reg := uint8((h >> 8) % uint64(len(regionNames)))
		sym := uint8((h >> 16) % uint64(len(symbolNames)))
		price := uint32(1800 + ((h >> 24) % 98200))
		vol := uint32(10 + ((h2) % (maxSyntheticVol - 10)))

		// Realistic multi-modal latency distribution (80us to 12,000us)
		bucketRoll := uint32((h2 >> 20) % 1000)
		var lat uint32
		switch {
		case bucketRoll < 700:
			lat = 80 + uint32((h2>>32)%570)
		case bucketRoll < 910:
			lat = 650 + uint32((h2>>32)%1750)
		case bucketRoll < 978:
			lat = 2400 + uint32((h2>>32)%4200)
		default:
			lat = 6600 + uint32((h2>>32)%(maxSyntheticLat-6600))
		}

		var sev uint8
		switch {
		case lat >= 6600:
			sev = 3 // CRIT
		case lat >= 2400:
			sev = 2 // DEGRADED
		case lat >= 900:
			sev = 1 // WARN
		default:
			sev = 0 // OK
		}

		// Deterministic 32-bit FNV-1a checksum per row
		var fnv uint32 = 2166136261
		fnv = (fnv ^ uint32(i+1)) * 16777619
		fnv = (fnv ^ (uint32(sec)<<24 | uint32(sev)<<16 | uint32(reg)<<8 | uint32(sym))) * 16777619
		fnv = (fnv ^ lat) * 16777619
		fnv = (fnv ^ price) * 16777619

		ds.sector[i] = sec
		ds.severity[i] = sev
		ds.region[i] = reg
		ds.symbol[i] = sym
		ds.priceCents[i] = price
		ds.volume[i] = vol
		ds.latencyUs[i] = lat
		ds.checksum[i] = fnv
	}

	return ds
}

func isASCIIDigits(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func matchRowIDSubstr(id uint32, needle string) bool {
	var buf [12]byte
	pos := len(buf)
	v := id
	if v == 0 {
		pos--
		buf[pos] = '0'
	} else {
		for v > 0 {
			pos--
			buf[pos] = byte('0' + v%10)
			v /= 10
		}
	}
	n := len(needle)
	digits := buf[pos:]
	if n > len(digits) {
		return false
	}
	limit := len(digits) - n
	for i := 0; i <= limit; i++ {
		match := true
		for j := 0; j < n; j++ {
			if digits[i+j] != needle[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func encodeQueryRequest(req QueryRequest) parallel.Bytes {
	search := strings.TrimSpace(strings.ToLower(req.Search))
	if len(search) > 64 {
		search = search[:64]
	}
	buf := make(parallel.Bytes, 23+len(search))
	putU32LE(buf[0:4], req.TotalRows)
	putU32LE(buf[4:8], uint32(req.SectorFilter))
	putU32LE(buf[8:12], uint32(req.SeverityFilter))
	putU32LE(buf[12:16], req.WindowOffset)
	putU32LE(buf[16:20], req.WindowLimit)
	buf[20] = req.SortMode
	putU16LE(buf[21:23], uint16(len(search)))
	copy(buf[23:], search)
	return buf
}

func decodeQueryRequest(raw parallel.Bytes) (QueryRequest, error) {
	if len(raw) < 23 {
		return QueryRequest{}, errors.New("scale: truncated query request")
	}
	sLen := int(u16LE(raw[21:23]))
	if 23+sLen > len(raw) {
		return QueryRequest{}, errors.New("scale: invalid query search length")
	}
	return QueryRequest{
		TotalRows:      u32LE(raw[0:4]),
		SectorFilter:   int32(u32LE(raw[4:8])),
		SeverityFilter: int32(u32LE(raw[8:12])),
		WindowOffset:   u32LE(raw[12:16]),
		WindowLimit:    u32LE(raw[16:20]),
		SortMode:       raw[20],
		Search:         string(raw[23 : 23+sLen]),
	}, nil
}

const (
	queryRespHeaderSize = 44
	queryRespHistSize   = histBucketCount * 4
	queryRespRowSize    = 24
)

func encodeQueryResponse(resp QueryResponse) parallel.Bytes {
	nRows := len(resp.Rows)
	buf := make(parallel.Bytes, queryRespHeaderSize+queryRespHistSize+nRows*queryRespRowSize)
	putU32LE(buf[0:4], resp.TotalRows)
	putU32LE(buf[4:8], resp.MatchedCount)
	putU32LE(buf[8:12], resp.WindowOffset)
	putU32LE(buf[12:16], resp.MinLatUs)
	putU32LE(buf[16:20], resp.MaxLatUs)
	putU32LE(buf[20:24], resp.AvgLatUs)
	putU32LE(buf[24:28], resp.P95LatUs)
	putU32LE(buf[28:32], resp.CritCount)
	putU32LE(buf[32:36], resp.WarnCount)
	putU32LE(buf[36:40], resp.WorkerUs)
	putU32LE(buf[40:44], uint32(nRows))

	off := queryRespHeaderSize
	for i := 0; i < histBucketCount; i++ {
		putU32LE(buf[off:off+4], resp.Histogram[i])
		off += 4
	}
	for i := 0; i < nRows; i++ {
		r := resp.Rows[i]
		putU32LE(buf[off:off+4], r.ID)
		buf[off+4] = r.Sector
		buf[off+5] = r.Severity
		buf[off+6] = r.Region
		buf[off+7] = r.Symbol
		putU32LE(buf[off+8:off+12], r.PriceCents)
		putU32LE(buf[off+12:off+16], r.Volume)
		putU32LE(buf[off+16:off+20], r.LatencyUs)
		putU32LE(buf[off+20:off+24], r.Checksum)
		off += queryRespRowSize
	}
	return buf
}

func decodeQueryResponse(raw parallel.Bytes) (QueryResponse, error) {
	if len(raw) < queryRespHeaderSize+queryRespHistSize {
		return QueryResponse{}, errors.New("scale: truncated query response")
	}
	var resp QueryResponse
	resp.TotalRows = u32LE(raw[0:4])
	resp.MatchedCount = u32LE(raw[4:8])
	resp.WindowOffset = u32LE(raw[8:12])
	resp.MinLatUs = u32LE(raw[12:16])
	resp.MaxLatUs = u32LE(raw[16:20])
	resp.AvgLatUs = u32LE(raw[20:24])
	resp.P95LatUs = u32LE(raw[24:28])
	resp.CritCount = u32LE(raw[28:32])
	resp.WarnCount = u32LE(raw[32:36])
	resp.WorkerUs = u32LE(raw[36:40])
	nRows := int(u32LE(raw[40:44]))

	off := queryRespHeaderSize
	for i := 0; i < histBucketCount; i++ {
		resp.Histogram[i] = u32LE(raw[off : off+4])
		off += 4
	}
	if off+nRows*queryRespRowSize > len(raw) {
		return QueryResponse{}, errors.New("scale: truncated query rows")
	}
	resp.Rows = make([]RowRecord, nRows)
	for i := 0; i < nRows; i++ {
		resp.Rows[i] = RowRecord{
			ID:         u32LE(raw[off : off+4]),
			Sector:     raw[off+4],
			Severity:   raw[off+5],
			Region:     raw[off+6],
			Symbol:     raw[off+7],
			PriceCents: u32LE(raw[off+8 : off+12]),
			Volume:     u32LE(raw[off+12 : off+16]),
			LatencyUs:  u32LE(raw[off+16 : off+20]),
			Checksum:   u32LE(raw[off+20 : off+24]),
		}
		off += queryRespRowSize
	}
	return resp, nil
}

func runQueryWindow(ctx context.Context, req QueryRequest) (QueryResponse, error) {
	start := time.Now()
	ds := getWorkerDataset(int(req.TotalRows))
	limit := req.WindowLimit
	if limit == 0 {
		limit = defaultPageSize
	}
	if limit > 1000 {
		limit = 1000
	}

	search := strings.TrimSpace(strings.ToLower(req.Search))
	hasSearch := len(search) > 0
	numericSearch := isASCIIDigits(search)

	// Precompute symbol/sector/region/severity match bitmasks for O(1) hot-loop search!
	var symMask uint32
	var secMask uint8
	var regMask uint8
	var sevMask uint8
	if hasSearch {
		for i, s := range symbolLower {
			if strings.Contains(s, search) {
				symMask |= 1 << uint(i)
			}
		}
		for i, s := range sectorLower {
			if strings.Contains(s, search) {
				secMask |= 1 << uint(i)
			}
		}
		for i, s := range regionLower {
			if strings.Contains(s, search) {
				regMask |= 1 << uint(i)
			}
		}
		for i, s := range severityLower {
			if strings.Contains(s, search) {
				sevMask |= 1 << uint(i)
			}
		}
	}

	var (
		matched      uint32
		minLat       uint32 = ^uint32(0)
		maxLat       uint32
		sumLat       uint64
		critCount    uint32
		warnCount    uint32
		fineBins     [fineBinCount]uint32
		matchedIdx   []uint32
		needIndexBuf = req.SortMode != SortByID
	)
	if needIndexBuf {
		matchedIdx = make([]uint32, 0, ds.size/4+64)
	}

	// Single-pass filter + stats + fine histogram (for P95 + 24 display buckets)
	// For SortByID, we also capture the requested window slice directly without
	// even allocating matchedIdx!
	winStart := req.WindowOffset
	winEnd := winStart + limit
	var directRows []RowRecord
	if !needIndexBuf {
		directRows = make([]RowRecord, 0, limit)
	}

	if req.SectorFilter < 0 && req.SeverityFilter < 0 && !hasSearch {
		if ctx.Err() != nil {
			return QueryResponse{}, ctx.Err()
		}
		matched = uint32(ds.size)
		sumLat = simdfast.SumUint32(ds.latencyUs)
		critCount = uint32(simdfast.CountByteEq(ds.severity, 3))
		warnCount = uint32(simdfast.CountByteEq(ds.severity, 1) + simdfast.CountByteEq(ds.severity, 2))
		if needIndexBuf {
			matchedIdx = make([]uint32, ds.size)
		}
		for i := 0; i < ds.size; i++ {
			if i&4095 == 0 && ctx.Err() != nil {
				return QueryResponse{}, ctx.Err()
			}
			lat := ds.latencyUs[i]
			if lat < minLat {
				minLat = lat
			}
			if lat > maxLat {
				maxLat = lat
			}
			bin := int((uint64(lat) * fineBinCount) / (maxSyntheticLat + 1))
			if bin >= fineBinCount {
				bin = fineBinCount - 1
			}
			fineBins[bin]++
			if needIndexBuf {
				matchedIdx[i] = uint32(i)
			}
		}
		if !needIndexBuf && winStart < matched {
			endIdx := int(winEnd)
			if endIdx > ds.size {
				endIdx = ds.size
			}
			for i := int(winStart); i < endIdx; i++ {
				directRows = append(directRows, RowRecord{
					ID:         uint32(i + 1),
					Sector:     ds.sector[i],
					Severity:   ds.severity[i],
					Region:     ds.region[i],
					Symbol:     ds.symbol[i],
					PriceCents: ds.priceCents[i],
					Volume:     ds.volume[i],
					LatencyUs:  ds.latencyUs[i],
					Checksum:   ds.checksum[i],
				})
			}
		}
	} else {
		for i := 0; i < ds.size; i++ {
			if i&4095 == 0 && ctx.Err() != nil {
				return QueryResponse{}, ctx.Err()
			}
			sec := ds.sector[i]
			if req.SectorFilter >= 0 && int32(sec) != req.SectorFilter {
				continue
			}
			sev := ds.severity[i]
			if req.SeverityFilter >= 0 && int32(sev) != req.SeverityFilter {
				continue
			}
			sym := ds.symbol[i]
			reg := ds.region[i]
			if hasSearch {
				hit := (symMask&(1<<sym)) != 0 ||
					(secMask&(1<<sec)) != 0 ||
					(regMask&(1<<reg)) != 0 ||
					(sevMask&(1<<sev)) != 0
				if !hit && numericSearch {
					hit = matchRowIDSubstr(uint32(i+1), search)
				}
				if !hit {
					continue
				}
			}

			lat := ds.latencyUs[i]
			if lat < minLat {
				minLat = lat
			}
			if lat > maxLat {
				maxLat = lat
			}
			sumLat += uint64(lat)
			if sev == 3 {
				critCount++
			} else if sev == 1 || sev == 2 {
				warnCount++
			}

			bin := int((uint64(lat) * fineBinCount) / (maxSyntheticLat + 1))
			if bin >= fineBinCount {
				bin = fineBinCount - 1
			}
			fineBins[bin]++

			if needIndexBuf {
				matchedIdx = append(matchedIdx, uint32(i))
			} else if matched >= winStart && matched < winEnd {
				directRows = append(directRows, RowRecord{
					ID:         uint32(i + 1),
					Sector:     sec,
					Severity:   sev,
					Region:     reg,
					Symbol:     sym,
					PriceCents: ds.priceCents[i],
					Volume:     ds.volume[i],
					LatencyUs:  lat,
					Checksum:   ds.checksum[i],
				})
			}
			matched++
		}
	}

	resp := QueryResponse{
		TotalRows:    uint32(ds.size),
		MatchedCount: matched,
		WindowOffset: winStart,
		CritCount:    critCount,
		WarnCount:    warnCount,
	}

	if matched == 0 {
		resp.WindowOffset = 0
		resp.WorkerUs = uint32(time.Since(start).Microseconds())
		return resp, nil
	}

	// Clamp windowOffset if filter reduced matched count below current offset
	if winStart >= matched {
		winStart = (matched / limit) * limit
		if winStart == matched && winStart >= limit {
			winStart -= limit
		}
		resp.WindowOffset = winStart
		// Re-slice directRows when clamped on SortByID
		if !needIndexBuf {
			directRows = collectIDWindow(ds, req, search, hasSearch, numericSearch, symMask, secMask, regMask, sevMask, winStart, limit)
		}
	}

	resp.MinLatUs = minLat
	resp.MaxLatUs = maxLat
	resp.AvgLatUs = uint32(sumLat / uint64(matched))

	// Collapse 240 fine bins into 24 histogram buckets & compute P95 latency
	p95Target := (uint64(matched)*95 + 99) / 100
	var cumulative uint64
	p95Found := false
	for b := 0; b < fineBinCount; b++ {
		c := fineBins[b]
		resp.Histogram[b/10] += c
		if !p95Found {
			cumulative += uint64(c)
			if cumulative >= p95Target {
				resp.P95LatUs = uint32(((uint64(b) + 1) * maxSyntheticLat) / fineBinCount)
				if resp.P95LatUs > maxLat {
					resp.P95LatUs = maxLat
				}
				if resp.P95LatUs < minLat {
					resp.P95LatUs = minLat
				}
				p95Found = true
			}
		}
	}

	if !needIndexBuf {
		resp.Rows = directRows
	} else {
		// O(N) counting sort descending by LatencyUs or Volume over matchedIdx
		var keySlice []uint32
		var maxKey int
		if req.SortMode == SortByLatencyDesc {
			keySlice = ds.latencyUs
			maxKey = maxSyntheticLat + 1
		} else {
			keySlice = ds.volume
			maxKey = maxSyntheticVol + 1
		}
		resp.Rows = extractCountingSortedDescWindow(ds, matchedIdx, keySlice, maxKey, int(winStart), int(limit))
	}

	elapsedUs := time.Since(start).Microseconds()
	if elapsedUs < 1 {
		elapsedUs = 1
	}
	resp.WorkerUs = uint32(elapsedUs)
	return resp, nil
}

func collectIDWindow(
	ds *workerDataset,
	req QueryRequest,
	search string,
	hasSearch, numericSearch bool,
	symMask uint32,
	secMask, regMask, sevMask uint8,
	winStart, limit uint32,
) []RowRecord {
	rows := make([]RowRecord, 0, limit)
	winEnd := winStart + limit
	var matched uint32
	for i := 0; i < ds.size; i++ {
		sec := ds.sector[i]
		if req.SectorFilter >= 0 && int32(sec) != req.SectorFilter {
			continue
		}
		sev := ds.severity[i]
		if req.SeverityFilter >= 0 && int32(sev) != req.SeverityFilter {
			continue
		}
		sym := ds.symbol[i]
		reg := ds.region[i]
		if hasSearch {
			hit := (symMask&(1<<sym)) != 0 ||
				(secMask&(1<<sec)) != 0 ||
				(regMask&(1<<reg)) != 0 ||
				(sevMask&(1<<sev)) != 0
			if !hit && numericSearch {
				hit = matchRowIDSubstr(uint32(i+1), search)
			}
			if !hit {
				continue
			}
		}
		if matched >= winStart && matched < winEnd {
			rows = append(rows, RowRecord{
				ID:         uint32(i + 1),
				Sector:     sec,
				Severity:   sev,
				Region:     reg,
				Symbol:     sym,
				PriceCents: ds.priceCents[i],
				Volume:     ds.volume[i],
				LatencyUs:  ds.latencyUs[i],
				Checksum:   ds.checksum[i],
			})
			if uint32(len(rows)) == limit {
				break
			}
		}
		matched++
	}
	return rows
}

func extractCountingSortedDescWindow(ds *workerDataset, indices []uint32, keys []uint32, maxKey int, offset, limit int) []RowRecord {
	if offset >= len(indices) || limit <= 0 {
		return nil
	}
	counts := make([]uint32, maxKey)
	for _, idx := range indices {
		k := int(keys[idx])
		if k >= maxKey {
			k = maxKey - 1
		}
		counts[k]++
	}

	// Find exact key range [lowKey..highKey] that overlaps [offset, offset+limit)
	// in descending order so we only materialize the visible window!
	endRank := offset + limit
	if endRank > len(indices) {
		endRank = len(indices)
	}
	wantCount := endRank - offset

	var rank int
	highKey := maxKey - 1
	lowKey := 0
	foundHigh := false
	for k := maxKey - 1; k >= 0; k-- {
		c := int(counts[k])
		if c == 0 {
			continue
		}
		if !foundHigh && rank+c > offset {
			highKey = k
			foundHigh = true
		}
		rank += c
		if rank >= endRank {
			lowKey = k
			break
		}
	}

	// Prefix offsets for keys in [lowKey..highKey] only
	span := highKey - lowKey + 1
	bucketCounts := make([]int, span)
	var beforeHigh int
	for k := maxKey - 1; k > highKey; k-- {
		beforeHigh += int(counts[k])
	}
	totalInSpan := 0
	for k := highKey; k >= lowKey; k-- {
		bucketCounts[highKey-k] = totalInSpan
		totalInSpan += int(counts[k])
	}

	orderedSpan := make([]uint32, totalInSpan)
	for _, idx := range indices {
		k := int(keys[idx])
		if k >= maxKey {
			k = maxKey - 1
		}
		if k < lowKey || k > highKey {
			continue
		}
		slot := highKey - k
		pos := bucketCounts[slot]
		orderedSpan[pos] = idx
		bucketCounts[slot] = pos + 1
	}

	localStart := offset - beforeHigh
	if localStart < 0 {
		localStart = 0
	}
	localEnd := localStart + wantCount
	if localEnd > len(orderedSpan) {
		localEnd = len(orderedSpan)
	}

	rows := make([]RowRecord, 0, localEnd-localStart)
	for _, idx := range orderedSpan[localStart:localEnd] {
		i := int(idx)
		rows = append(rows, RowRecord{
			ID:         idx + 1,
			Sector:     ds.sector[i],
			Severity:   ds.severity[i],
			Region:     ds.region[i],
			Symbol:     ds.symbol[i],
			PriceCents: ds.priceCents[i],
			Volume:     ds.volume[i],
			LatencyUs:  ds.latencyUs[i],
			Checksum:   ds.checksum[i],
		})
	}
	return rows
}

func encodeComputeChunkReq(req ComputeChunkReq) parallel.Bytes {
	buf := make(parallel.Bytes, 16)
	putU32LE(buf[0:4], req.ChunkID)
	putU32LE(buf[4:8], req.Start)
	putU32LE(buf[8:12], req.Count)
	putU32LE(buf[12:16], req.Rounds)
	return buf
}

func decodeComputeChunkReq(raw parallel.Bytes) (ComputeChunkReq, error) {
	if len(raw) < 16 {
		return ComputeChunkReq{}, errors.New("scale: truncated compute chunk request")
	}
	return ComputeChunkReq{
		ChunkID: u32LE(raw[0:4]),
		Start:   u32LE(raw[4:8]),
		Count:   u32LE(raw[8:12]),
		Rounds:  u32LE(raw[12:16]),
	}, nil
}

func encodeComputeChunkResp(resp ComputeChunkResp) parallel.Bytes {
	buf := make(parallel.Bytes, 28)
	putU32LE(buf[0:4], resp.ChunkID)
	putU32LE(buf[4:8], resp.PrimeCount)
	putU64LE(buf[8:16], resp.Hash)
	putU64LE(buf[16:24], resp.Checksum)
	putU32LE(buf[24:28], resp.WorkerUs)
	return buf
}

func decodeComputeChunkResp(raw parallel.Bytes) (ComputeChunkResp, error) {
	if len(raw) < 28 {
		return ComputeChunkResp{}, errors.New("scale: truncated compute chunk response")
	}
	return ComputeChunkResp{
		ChunkID:    u32LE(raw[0:4]),
		PrimeCount: u32LE(raw[4:8]),
		Hash:       u64LE(raw[8:16]),
		Checksum:   u64LE(raw[16:24]),
		WorkerUs:   u32LE(raw[24:28]),
	}, nil
}

func isPrimeU32(n uint32) bool {
	if n < 2 {
		return false
	}
	if n == 2 || n == 3 {
		return true
	}
	if n%2 == 0 || n%3 == 0 {
		return false
	}
	for d := uint32(5); d*d <= n; d += 6 {
		if n%d == 0 || n%(d+2) == 0 {
			return false
		}
	}
	return true
}

func runComputeChunk(ctx context.Context, req ComputeChunkReq) (ComputeChunkResp, error) {
	start := time.Now()
	const (
		fnvOffset64 uint64 = 14695981039346656037
		fnvPrime64  uint64 = 1099511628211
	)
	var primes uint32
	hash := fnvOffset64 ^ uint64(req.ChunkID)
	var checksum uint64

	end := req.Start + req.Count
	for n := req.Start; n < end; n++ {
		if (n-req.Start)&1023 == 0 && ctx.Err() != nil {
			return ComputeChunkResp{}, ctx.Err()
		}
		if isPrimeU32(n) {
			primes++
			hash ^= uint64(n)
			hash *= fnvPrime64
			checksum += uint64(n)
		}
	}

	// Deterministic iterative FNV-1a avalanche rounds to simulate heavy
	// zero-allocation numerical / risk-scoring workloads in Wasm.
	acc := hash ^ (uint64(primes) << 32) ^ 0x9e3779b97f4a7c15
	for r := uint32(0); r < req.Rounds; r++ {
		if r&4095 == 0 && ctx.Err() != nil {
			return ComputeChunkResp{}, ctx.Err()
		}
		acc ^= uint64(r) + (acc >> 17)
		acc *= fnvPrime64
		acc ^= acc >> 29
		checksum ^= acc & 0xffff
	}

	elapsedUs := time.Since(start).Microseconds()
	if elapsedUs < 1 {
		elapsedUs = 1
	}
	return ComputeChunkResp{
		ChunkID:    req.ChunkID,
		PrimeCount: primes,
		Hash:       acc,
		Checksum:   checksum,
		WorkerUs:   uint32(elapsedUs),
	}, nil
}

// QueryWindowTask executes a 100k-row worker-resident flat-array query and
// returns only the serialized stats, histogram, and visible row window.
var QueryWindowTask = parallel.Define[parallel.Bytes, parallel.Bytes](
	ScaleReg,
	"scale.queryWindow",
	func(ctx context.Context, raw parallel.Bytes) (parallel.Bytes, error) {
		req, err := decodeQueryRequest(raw)
		if err != nil {
			return nil, err
		}
		resp, err := runQueryWindow(ctx, req)
		if err != nil {
			return nil, err
		}
		return encodeQueryResponse(resp), nil
	},
)

// ComputeChunkTask executes a deterministic prime-sieve + iterative FNV-1a
// compute kernel for the 1-Worker vs N-Workers speedup benchmark.
var ComputeChunkTask = parallel.Define[parallel.Bytes, parallel.Bytes](
	ScaleReg,
	"scale.computeChunk",
	func(ctx context.Context, raw parallel.Bytes) (parallel.Bytes, error) {
		req, err := decodeComputeChunkReq(raw)
		if err != nil {
			return nil, err
		}
		resp, err := runComputeChunk(ctx, req)
		if err != nil {
			return nil, err
		}
		return encodeComputeChunkResp(resp), nil
	},
)
