//go:build darwin && arm64 && cgo

#import <Foundation/Foundation.h>
#import <CoreML/CoreML.h>

// Only model arrays cross this bridge; no request text or exception payload is
// returned or logged. The parent process enforces compilation/inference budgets.
int wingsh_ml_compile(const char *source, const char *destination, char **reason) {
    @autoreleasepool { @try {
        NSError *error = nil;
        NSURL *compiled = [MLModel compileModelAtURL:[NSURL fileURLWithPath:@(source)] error:&error];
        if (!compiled) { *reason = strdup(error.localizedDescription.UTF8String ?: "Core ML returned an unspecified error"); return 1; }
        BOOL moved = [[NSFileManager defaultManager] moveItemAtURL:compiled
            toURL:[NSURL fileURLWithPath:@(destination)] error:&error];
        if (!moved) {
            *reason = strdup(error.localizedDescription.UTF8String ?: "Core ML returned an unspecified error");
            [[NSFileManager defaultManager] removeItemAtURL:compiled error:nil];
        }
        return moved ? 0 : 2;
    } @catch (NSException *exception) { return 3; } }
}

void *wingsh_ml_open(const char *path) {
    @autoreleasepool { @try {
        MLModelConfiguration *config = [[MLModelConfiguration alloc] init];
        config.computeUnits = MLComputeUnitsAll;
        NSError *error = nil;
        MLModel *model = [MLModel modelWithContentsOfURL:[NSURL fileURLWithPath:@(path)] configuration:config error:&error];
        [config release];
        return model ? [model retain] : NULL;
    } @catch (NSException *exception) { return NULL; } }
}

void wingsh_ml_close(void *model) { [(MLModel *)model release]; }

int wingsh_ml_predict(void *handle, const int *ids, int count, float *logits) {
    @autoreleasepool { @try {
        if (!handle || count < 2 || count > 512) return 1;
        NSError *error = nil;
        MLMultiArray *input = [[MLMultiArray alloc] initWithShape:@[@1, @512]
            dataType:MLMultiArrayDataTypeInt32 error:&error];
        MLMultiArray *mask = [[MLMultiArray alloc] initWithShape:@[@1, @1, @1, @512]
            dataType:MLMultiArrayDataTypeFloat16 error:&error];
        if (!input || !mask) { [input release]; [mask release]; return 2; }
        int32_t *tokens = input.dataPointer;
        __fp16 *bias = mask.dataPointer;
        for (int i = 0; i < 512; i++) { tokens[i] = i < count ? ids[i] : 1; bias[i] = i < count ? 0 : -10000; }
        MLDictionaryFeatureProvider *provider = [[MLDictionaryFeatureProvider alloc]
            initWithDictionary:@{@"input_ids":input, @"attention_bias":mask} error:&error];
        [input release]; [mask release];
        if (!provider) return 3;
        id<MLFeatureProvider> result = [(MLModel *)handle predictionFromFeatures:provider error:&error];
        [provider release];
        MLMultiArray *array = [[result featureValueForName:@"logits"] multiArrayValue];
        if (!array || array.dataType != MLMultiArrayDataTypeFloat32 || array.shape.count != 3 ||
            array.shape[0].intValue != 1 || array.shape[1].intValue != 512 || array.shape[2].intValue != 21) return 4;
        const float *values = array.dataPointer;
        NSInteger row = array.strides[1].integerValue, col = array.strides[2].integerValue;
        for (int i = 0; i < count; i++) for (int j = 0; j < 21; j++) logits[i*21+j] = values[i*row+j*col];
        return 0;
    } @catch (NSException *exception) { return 5; } }
}
