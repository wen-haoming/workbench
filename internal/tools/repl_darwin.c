//go:build darwin

#include "repl_darwin.h"
#include <JavaScriptCore/JavaScriptCore.h>
#include <stdlib.h>
#include <string.h>

extern char *wb_go_repl_call(uintptr_t handle, const char *op, const char *argsJSON, char **outErr);
extern char *wb_go_repl_write(uintptr_t handle, const char *text);
extern char *wb_go_repl_sleep(uintptr_t handle, int ms);

static char *js_string_to_cstr(JSStringRef str) {
    if (!str) return NULL;
    size_t maxSize = JSStringGetMaximumUTF8CStringSize(str);
    char *buf = (char *)malloc(maxSize);
    if (!buf) return NULL;
    JSStringGetUTF8CString(str, buf, maxSize);
    return buf;
}

static char *js_value_to_cstr(JSContextRef ctx, JSValueRef val) {
    if (!val) return NULL;
    JSStringRef s = JSValueToStringCopy(ctx, val, NULL);
    if (!s) return NULL;
    char *out = js_string_to_cstr(s);
    JSStringRelease(s);
    return out;
}

static JSValueRef make_js_error(JSContextRef ctx, const char *msg) {
    JSStringRef s = JSStringCreateWithUTF8CString(msg ? msg : "unknown error");
    JSValueRef args[1] = { JSValueMakeString(ctx, s) };
    JSStringRelease(s);
    return JSObjectMakeError(ctx, 1, args, NULL);
}

static JSValueRef native_call(JSContextRef ctx, JSObjectRef function, JSObjectRef thisObject,
                              size_t argumentCount, const JSValueRef arguments[], JSValueRef *exception) {
    (void)function;
    uintptr_t handle = (uintptr_t)JSObjectGetPrivate(thisObject);
    if (handle == 0) {
        *exception = make_js_error(ctx, "invalid REPL handle");
        return JSValueMakeUndefined(ctx);
    }
    if (argumentCount < 1) {
        *exception = make_js_error(ctx, "wb.__call requires operation name");
        return JSValueMakeUndefined(ctx);
    }
    char *op = js_value_to_cstr(ctx, arguments[0]);
    char *argsJSON = NULL;
    if (argumentCount >= 2 && !JSValueIsUndefined(ctx, arguments[1]) && !JSValueIsNull(ctx, arguments[1])) {
        argsJSON = js_value_to_cstr(ctx, arguments[1]);
    } else {
        argsJSON = strdup("{}");
    }

    char *errMsg = NULL;
    char *resJSON = wb_go_repl_call(handle, op ? op : "", argsJSON ? argsJSON : "{}", &errMsg);
    free(op);
    free(argsJSON);

    if (errMsg != NULL) {
        *exception = make_js_error(ctx, errMsg);
        free(errMsg);
        if (resJSON) free(resJSON);
        return JSValueMakeUndefined(ctx);
    }
    if (!resJSON) {
        return JSValueMakeNull(ctx);
    }
    JSStringRef resStr = JSStringCreateWithUTF8CString(resJSON);
    free(resJSON);
    JSValueRef jsVal = JSValueMakeString(ctx, resStr);
    JSStringRelease(resStr);
    return jsVal;
}

static JSValueRef native_write(JSContextRef ctx, JSObjectRef function, JSObjectRef thisObject,
                               size_t argumentCount, const JSValueRef arguments[], JSValueRef *exception) {
    (void)function;
    uintptr_t handle = (uintptr_t)JSObjectGetPrivate(thisObject);
    if (handle == 0) {
        *exception = make_js_error(ctx, "invalid REPL handle");
        return JSValueMakeUndefined(ctx);
    }
    char *text = NULL;
    if (argumentCount >= 1 && !JSValueIsUndefined(ctx, arguments[0])) {
        text = js_value_to_cstr(ctx, arguments[0]);
    } else {
        text = strdup("");
    }
    char *errMsg = wb_go_repl_write(handle, text ? text : "");
    free(text);
    if (errMsg != NULL) {
        *exception = make_js_error(ctx, errMsg);
        free(errMsg);
    }
    return JSValueMakeUndefined(ctx);
}

static JSValueRef native_sleep(JSContextRef ctx, JSObjectRef function, JSObjectRef thisObject,
                               size_t argumentCount, const JSValueRef arguments[], JSValueRef *exception) {
    (void)function;
    uintptr_t handle = (uintptr_t)JSObjectGetPrivate(thisObject);
    if (handle == 0) {
        *exception = make_js_error(ctx, "invalid REPL handle");
        return JSValueMakeUndefined(ctx);
    }
    int ms = 100;
    if (argumentCount >= 1 && JSValueIsNumber(ctx, arguments[0])) {
        double d = JSValueToNumber(ctx, arguments[0], NULL);
        ms = (int)d;
    }
    char *errMsg = wb_go_repl_sleep(handle, ms);
    if (errMsg != NULL) {
        *exception = make_js_error(ctx, errMsg);
        free(errMsg);
    }
    return JSValueMakeUndefined(ctx);
}

static JSClassRef get_native_class(void) {
    static JSClassRef cls = NULL;
    if (!cls) {
        JSClassDefinition def = kJSClassDefinitionEmpty;
        def.className = "WorkbenchNative";
        cls = JSClassCreate(&def);
    }
    return cls;
}

wb_jsc_ctx_t wb_jsc_create(uintptr_t handle) {
    JSGlobalContextRef ctx = JSGlobalContextCreate(NULL);
    if (!ctx) return NULL;

    JSObjectRef globalObj = JSContextGetGlobalObject(ctx);
    JSObjectRef nativeObj = JSObjectMake(ctx, get_native_class(), (void *)handle);

    JSStringRef callName = JSStringCreateWithUTF8CString("call");
    JSObjectRef callFn = JSObjectMakeFunctionWithCallback(ctx, callName, native_call);
    JSObjectSetProperty(ctx, nativeObj, callName, callFn, kJSPropertyAttributeReadOnly | kJSPropertyAttributeDontDelete, NULL);
    JSStringRelease(callName);

    JSStringRef writeName = JSStringCreateWithUTF8CString("write");
    JSObjectRef writeFn = JSObjectMakeFunctionWithCallback(ctx, writeName, native_write);
    JSObjectSetProperty(ctx, nativeObj, writeName, writeFn, kJSPropertyAttributeReadOnly | kJSPropertyAttributeDontDelete, NULL);
    JSStringRelease(writeName);

    JSStringRef sleepName = JSStringCreateWithUTF8CString("sleep");
    JSObjectRef sleepFn = JSObjectMakeFunctionWithCallback(ctx, sleepName, native_sleep);
    JSObjectSetProperty(ctx, nativeObj, sleepName, sleepFn, kJSPropertyAttributeReadOnly | kJSPropertyAttributeDontDelete, NULL);
    JSStringRelease(sleepName);

    JSStringRef propName = JSStringCreateWithUTF8CString("__wbNative");
    JSObjectSetProperty(ctx, globalObj, propName, nativeObj, kJSPropertyAttributeDontEnum | kJSPropertyAttributeReadOnly | kJSPropertyAttributeDontDelete, NULL);
    JSStringRelease(propName);

    return (wb_jsc_ctx_t)ctx;
}

void wb_jsc_release(wb_jsc_ctx_t ctxPtr) {
    if (ctxPtr) {
        JSGlobalContextRelease((JSGlobalContextRef)ctxPtr);
    }
}

bool wb_jsc_eval(wb_jsc_ctx_t ctxPtr, const char *code, char **outResult, char **outErr) {
    *outResult = NULL;
    *outErr = NULL;
    if (!ctxPtr || !code) {
        *outErr = strdup("REPL context not initialized");
        return false;
    }
    JSGlobalContextRef ctx = (JSGlobalContextRef)ctxPtr;
    JSStringRef script = JSStringCreateWithUTF8CString(code);
    JSValueRef exception = NULL;
    JSValueRef res = JSEvaluateScript(ctx, script, NULL, NULL, 1, &exception);
    JSStringRelease(script);

    if (exception != NULL) {
        char *excStr = js_value_to_cstr(ctx, exception);
        // Try to append line number if present on error object
        if (JSValueIsObject(ctx, exception)) {
            JSObjectRef excObj = JSValueToObject(ctx, exception, NULL);
            JSStringRef lineKey = JSStringCreateWithUTF8CString("line");
            JSValueRef lineVal = JSObjectGetProperty(ctx, excObj, lineKey, NULL);
            JSStringRelease(lineKey);
            if (lineVal && JSValueIsNumber(ctx, lineVal)) {
                int lineNo = (int)JSValueToNumber(ctx, lineVal, NULL);
                size_t len = (excStr ? strlen(excStr) : 0) + 32;
                char *buf = (char *)malloc(len);
                if (buf) {
                    snprintf(buf, len, "%s (line %d)", excStr ? excStr : "JS error", lineNo);
                    free(excStr);
                    excStr = buf;
                }
            }
        }
        *outErr = excStr ? excStr : strdup("JS evaluation error");
        return false;
    }

    if (!res || JSValueIsUndefined(ctx, res)) {
        return true;
    }
    if (JSValueIsString(ctx, res)) {
        *outResult = js_value_to_cstr(ctx, res);
        return true;
    }
    JSStringRef jsonStr = JSValueCreateJSONString(ctx, res, 0, NULL);
    if (jsonStr) {
        *outResult = js_string_to_cstr(jsonStr);
        JSStringRelease(jsonStr);
        return true;
    }
    *outResult = js_value_to_cstr(ctx, res);
    return true;
}
