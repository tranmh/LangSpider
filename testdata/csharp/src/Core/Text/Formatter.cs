using Acme.Core.Models;
using Self = Acme.Core.Text.Formatter;

namespace Acme.Core.Text
{
    public static class Formatter
    {
        public static string Format(object o) => o is Order { Total: var Money } ? nameof(Order) : Money.ToString();
    }
    namespace Inner { internal struct T { } }
}
