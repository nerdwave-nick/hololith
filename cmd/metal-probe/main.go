//go:build darwin

// Command metal-probe checks whether this macOS machine (a CI runner) exposes a usable Metal
// device: it compiles a compute and a render shader from source at runtime, runs
// compute-then-draw into a 64x64 texture, reads it back and checks every pixel. It prints one JSON
// line and exits non-zero on failure. See the lit ticket "Probe Metal availability on GitHub
// Actions macOS runners" (project feat/hololith).
package main

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Metal -framework Foundation
#import <Foundation/Foundation.h>
#import <Metal/Metal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

static const char *kSource =
    "#include <metal_stdlib>\n"
    "using namespace metal;\n"
    "kernel void fill(device uint *buf [[buffer(0)]], uint id [[thread_position_in_grid]]) {\n"
    "  buf[id] = id * 2654435761u;\n"
    "}\n"
    "struct V { float4 pos [[position]]; };\n"
    "vertex V vs(uint vid [[vertex_id]]) {\n"
    "  float2 p[3] = { float2(-1.0, -1.0), float2(3.0, -1.0), float2(-1.0, 3.0) };\n"
    "  V o; o.pos = float4(p[vid], 0.0, 1.0); return o;\n"
    "}\n"
    "fragment float4 fs(V in [[stage_in]], constant uint *buf [[buffer(0)]]) {\n"
    "  uint x = uint(in.pos.x), y = uint(in.pos.y);\n"
    "  uint v = buf[(y * 64u + x) % 4096u];\n"
    "  return float4(float(v & 255u) / 255.0, float((v >> 8) & 255u) / 255.0, float((v >> 16) & 255u) / 255.0, 1.0);\n"
    "}\n";

// category: "no_device" (no usable Metal device: try a GPU runner) vs "shader"/"pipeline"/"execution"
// (Metal present, our code or the runner failed) vs "pixels" (ran, wrong result).
static int fail_cat(char *out, int outlen, const char *cat, const char *what, NSError *err);
static int fail(char *out, int outlen, const char *what, NSError *err) {
    const char *cat = "execution";
    if (strstr(what, "MTLCreateSystemDefaultDevice")) cat = "no_device";
    else if (strstr(what, "newLibrary")) cat = "shader";
    else if (strstr(what, "pipeline")) cat = "pipeline";
    return fail_cat(out, outlen, cat, what, err);
}
static int fail_cat(char *out, int outlen, const char *cat, const char *what, NSError *err) {
    NSString *msg = err ? err.localizedDescription : @"";
    msg = [msg stringByReplacingOccurrencesOfString:@"\"" withString:@"'"];
    msg = [msg stringByReplacingOccurrencesOfString:@"\n" withString:@" "];
    snprintf(out, outlen, "{\"metal\":false,\"category\":\"%s\",\"stage\":\"%s\",\"error\":\"%s\",\"os\":\"%s\"}", cat, what, msg.UTF8String,
             [[NSProcessInfo processInfo] operatingSystemVersionString].UTF8String);
    return 1;
}

int hololith_metal_probe(char *out, int outlen) {
    @autoreleasepool {
        id<MTLDevice> dev = MTLCreateSystemDefaultDevice();
        if (!dev) return fail(out, outlen, "MTLCreateSystemDefaultDevice returned nil", nil);
        NSError *err = nil;
        id<MTLLibrary> lib = [dev newLibraryWithSource:[NSString stringWithUTF8String:kSource] options:nil error:&err];
        if (!lib) return fail(out, outlen, "newLibraryWithSource", err);
        id<MTLComputePipelineState> cps = [dev newComputePipelineStateWithFunction:[lib newFunctionWithName:@"fill"] error:&err];
        if (!cps) return fail(out, outlen, "compute pipeline", err);
        MTLRenderPipelineDescriptor *rpd = [MTLRenderPipelineDescriptor new];
        rpd.vertexFunction = [lib newFunctionWithName:@"vs"];
        rpd.fragmentFunction = [lib newFunctionWithName:@"fs"];
        rpd.colorAttachments[0].pixelFormat = MTLPixelFormatBGRA8Unorm;
        id<MTLRenderPipelineState> rps = [dev newRenderPipelineStateWithDescriptor:rpd error:&err];
        if (!rps) return fail(out, outlen, "render pipeline", err);

        id<MTLBuffer> data = [dev newBufferWithLength:4096 * 4 options:MTLResourceStorageModeShared];
        MTLTextureDescriptor *td = [MTLTextureDescriptor texture2DDescriptorWithPixelFormat:MTLPixelFormatBGRA8Unorm width:64 height:64 mipmapped:NO];
        td.usage = MTLTextureUsageRenderTarget;
        td.storageMode = MTLStorageModePrivate;
        id<MTLTexture> tex = [dev newTextureWithDescriptor:td];
        id<MTLBuffer> rb = [dev newBufferWithLength:64 * 64 * 4 options:MTLResourceStorageModeShared];
        id<MTLCommandQueue> q = [dev newCommandQueue];
        id<MTLCommandBuffer> cb = [q commandBuffer];

        id<MTLComputeCommandEncoder> ce = [cb computeCommandEncoder];
        [ce setComputePipelineState:cps];
        [ce setBuffer:data offset:0 atIndex:0];
        [ce dispatchThreads:MTLSizeMake(4096, 1, 1) threadsPerThreadgroup:MTLSizeMake(64, 1, 1)];
        [ce endEncoding];

        MTLRenderPassDescriptor *rp = [MTLRenderPassDescriptor renderPassDescriptor];
        rp.colorAttachments[0].texture = tex;
        rp.colorAttachments[0].loadAction = MTLLoadActionClear;
        rp.colorAttachments[0].storeAction = MTLStoreActionStore;
        rp.colorAttachments[0].clearColor = MTLClearColorMake(0, 0, 0, 1);
        id<MTLRenderCommandEncoder> re = [cb renderCommandEncoderWithDescriptor:rp];
        [re setRenderPipelineState:rps];
        [re setFragmentBuffer:data offset:0 atIndex:0];
        [re drawPrimitives:MTLPrimitiveTypeTriangle vertexStart:0 vertexCount:3];
        [re endEncoding];

        id<MTLBlitCommandEncoder> be = [cb blitCommandEncoder];
        [be copyFromTexture:tex sourceSlice:0 sourceLevel:0 sourceOrigin:MTLOriginMake(0, 0, 0) sourceSize:MTLSizeMake(64, 64, 1)
                   toBuffer:rb destinationOffset:0 destinationBytesPerRow:64 * 4 destinationBytesPerImage:64 * 64 * 4];
        [be endEncoding];

        CFAbsoluteTime t0 = CFAbsoluteTimeGetCurrent();
        [cb commit];
        [cb waitUntilCompleted];
        double ms = (CFAbsoluteTimeGetCurrent() - t0) * 1000.0;
        if (cb.error) return fail(out, outlen, "command buffer", cb.error);

        const uint8_t *px = (const uint8_t *)rb.contents;
        int bad = 0;
        for (uint32_t y = 0; y < 64; y++) {
            for (uint32_t x = 0; x < 64; x++) {
                uint32_t v = (y * 64u + x) % 4096u * 2654435761u;
                const uint8_t *p = px + (y * 64 + x) * 4;  // BGRA
                int eb = (v >> 16) & 255, eg = (v >> 8) & 255, er = v & 255;
                if (abs(p[0] - eb) > 1 || abs(p[1] - eg) > 1 || abs(p[2] - er) > 1) bad++;
            }
        }
        NSString *fam = @"";
        MTLGPUFamily fams[] = {MTLGPUFamilyApple7, MTLGPUFamilyApple8, MTLGPUFamilyApple9, MTLGPUFamilyMac2};
        const char *names[] = {"Apple7", "Apple8", "Apple9", "Mac2"};
        for (int i = 0; i < 4; i++)
            if ([dev supportsFamily:fams[i]]) fam = [fam stringByAppendingFormat:@"%s%s", fam.length ? "," : "", names[i]];
        snprintf(out, outlen,
                 "{\"metal\":true,\"device\":\"%s\",\"families\":\"%s\",\"unified_memory\":%s,\"low_power\":%s,"
                 "\"os\":\"%s\",\"gpu_ms\":%.3f,\"pixels\":4096,\"bad_pixels\":%d,\"category\":\"%s\",\"verdict\":\"%s\"}",
                 dev.name.UTF8String, fam.UTF8String, dev.hasUnifiedMemory ? "true" : "false", dev.isLowPower ? "true" : "false",
                 [[NSProcessInfo processInfo] operatingSystemVersionString].UTF8String, ms, bad, bad ? "pixels" : "ok", bad ? "fail" : "pass");
        return bad ? 1 : 0;
    }
}
*/
import "C"

import (
	"fmt"
	"os"
	"unsafe"
)

func main() {
	buf := make([]byte, 8192)
	rc := C.hololith_metal_probe((*C.char)(unsafe.Pointer(&buf[0])), C.int(len(buf)))
	fmt.Println(C.GoString((*C.char)(unsafe.Pointer(&buf[0]))))
	if rc != 0 {
		os.Exit(1)
	}
}
