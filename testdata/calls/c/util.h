#ifndef UTIL_H
#define UTIL_H
#ifdef __cplusplus
extern "C" {
#endif
int util_sum(int a, int b);
static inline int util_min(int a, int b) { return a < b ? a : b; }
#ifdef __cplusplus
}
#endif
#endif
