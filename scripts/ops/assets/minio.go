// Standalone S3 object transfer helper. Build with the existing services module.
// Only the fixed loopback endpoint is supported. Credentials arrive over stdin.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

type Object struct {
	Key, ETag, Digest, Type, Encoding, Language, Disposition, Cache string
	Size                                                            int64
	Meta                                                            map[string]string
}
type Bucket struct {
	Name, Region string
	Objects      []Object
}
type Index struct {
	Buckets []Bucket
	Count   int
	Bytes   int64
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}
func require(ok bool) {
	if !ok {
		panic(errors.New("object invariant failed"))
	}
}
func path(i int) string { return filepath.Join("minio", fmt.Sprintf("%08d.bin", i)) }

func list(ctx context.Context, c *minio.Client) Index {
	var result Index
	buckets, err := c.ListBuckets(ctx)
	must(err)
	for _, b := range buckets {
		cfg, err := c.GetBucketVersioning(ctx, b.Name)
		must(err)
		require(cfg.Status == "") // avoid silently dropping history
		region, err := c.GetBucketLocation(ctx, b.Name)
		must(err)
		bucket := Bucket{Name: b.Name, Region: region}
		for item := range c.ListObjects(ctx, b.Name, minio.ListObjectsOptions{Recursive: true}) {
			must(item.Err)
			result.Bytes += item.Size
			result.Count++
			require(item.Size >= 0 && result.Bytes <= 1<<30 && result.Count <= 100000)
			bucket.Objects = append(bucket.Objects, Object{Key: item.Key, ETag: item.ETag, Size: item.Size})
		}
		result.Buckets = append(result.Buckets, bucket)
	}
	return result
}

func download(ctx context.Context, c *minio.Client, b string, obj *Object, out io.Writer) string {
	opts := minio.GetObjectOptions{}
	if obj.ETag != "" {
		must(opts.SetMatchETag(obj.ETag))
	}
	body, err := c.GetObject(ctx, b, obj.Key, opts)
	must(err)
	defer body.Close()
	meta, err := body.Stat()
	must(err)
	require(meta.Size == obj.Size)
	obj.Type = meta.ContentType
	obj.Meta = meta.UserMetadata
	obj.Encoding = meta.Metadata.Get("Content-Encoding")
	obj.Language = meta.Metadata.Get("Content-Language")
	obj.Disposition = meta.Metadata.Get("Content-Disposition")
	obj.Cache = meta.Metadata.Get("Cache-Control")
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(h, out), io.LimitReader(body, obj.Size+1))
	must(err)
	require(n == obj.Size)
	return fmt.Sprintf("%x", h.Sum(nil))
}

func backup(ctx context.Context, c *minio.Client) Index {
	original := list(ctx, c)
	require(len(original.Buckets) > 0)
	data, err := json.Marshal(original)
	must(err)
	var idx Index
	must(json.Unmarshal(data, &idx))
	must(os.Mkdir("minio", 0700))
	i := 0
	for _, b := range idx.Buckets {
		for j := range b.Objects {
			obj := &b.Objects[j]
			f, err := os.OpenFile(path(i), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			must(err)
			obj.Digest = download(ctx, c, b.Name, obj, f)
			must(f.Close())
			i++
		}
	}
	require(reflect.DeepEqual(original, list(ctx, c)))
	data, err = json.Marshal(idx)
	must(err)
	must(os.WriteFile("minio/index.json", data, 0600))
	return idx
}

// This mode runs only in the isolated service network namespace. Refuse any existing bucket.
func restore(ctx context.Context, c *minio.Client) Index {
	require(len(list(ctx, c).Buckets) == 0)
	data, err := os.ReadFile("minio/index.json")
	must(err)
	var idx Index
	must(json.Unmarshal(data, &idx))
	require(len(idx.Buckets) > 0)
	i := 0
	for _, b := range idx.Buckets {
		must(c.MakeBucket(ctx, b.Name, minio.MakeBucketOptions{Region: b.Region}))
		for _, obj := range b.Objects {
			f, err := os.Open(path(i))
			must(err)
			_, err = c.PutObject(ctx, b.Name, obj.Key, f, obj.Size, minio.PutObjectOptions{ContentType: obj.Type, UserMetadata: obj.Meta, ContentEncoding: obj.Encoding, ContentLanguage: obj.Language, ContentDisposition: obj.Disposition, CacheControl: obj.Cache})
			must(f.Close())
			must(err)
			replica := obj
			replica.ETag = ""
			require(download(ctx, c, b.Name, &replica, io.Discard) == obj.Digest)
			obj.ETag = ""
			require(reflect.DeepEqual(obj, replica))
			i++
		}
	}
	actual := list(ctx, c)
	require(i == idx.Count && actual.Count == idx.Count && actual.Bytes == idx.Bytes && len(actual.Buckets) == len(idx.Buckets))
	return idx
}
func main() {
	defer func() {
		if recover() != nil {
			fmt.Fprintln(os.Stderr, "object operation failed (details withheld)")
			os.Exit(1)
		}
	}()
	var keys [2]string
	must(json.NewDecoder(os.Stdin).Decode(&keys))
	require(keys[0] != "" && keys[1] != "")
	transport, err := minio.DefaultTransport(false)
	must(err)
	transport.Proxy = nil
	c, err := minio.New("127.0.0.1:9000", &minio.Options{Creds: credentials.NewStaticV4(keys[0], keys[1], ""), Transport: transport, BucketLookup: minio.BucketLookupPath})
	must(err)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	var idx Index
	switch os.Args[1] {
	case "backup":
		idx = backup(ctx, c)
	case "drill":
		require(keys[0] == "isolated-drill")
		idx = restore(ctx, c)
	default:
		panic("invalid mode")
	}
	fmt.Printf("buckets=%d objects=%d bytes=%d\n", len(idx.Buckets), idx.Count, idx.Bytes)
}
