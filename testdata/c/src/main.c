#include <stdio.h>
#include <sys/stat.h>
#include <zlib.h>
#include <openssl/ssl.h>
#include "calc.h"
#include "gen.h"
#include <settings.h>
#include "util/str.h"
#include "../data/table.def"
#include "config.h"
#include <calc/version.h>
#include "util/missing.h"
#include MACRO
/*
#include "commented.h"
*/
#if defined(X)
#  include "a.h"
#else
#include "b.h" // trailing
#endif
#if __has_include(<x.h>)
# include_next <errno.h>
#endif
int main(void) { return calc(1); }
