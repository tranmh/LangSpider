namespace Acme.Core.Models;

public partial class Order
{
    public Money Total() => new Money(1) + Util.Sum(lines);
    private int T => 0;
}
