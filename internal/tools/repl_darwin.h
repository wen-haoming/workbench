#ifndef WB_REPL_DARWIN_H
#define WB_REPL_DARWIN_H

#include <stdbool.h>
#include <stdint.h>

typedef void *wb_jsc_ctx_t;

wb_jsc_ctx_t wb_jsc_create(uintptr_t handle);
void wb_jsc_release(wb_jsc_ctx_t ctx);
bool wb_jsc_eval(wb_jsc_ctx_t ctx, const char *code, char **outResult, char **outErr);

#endif
